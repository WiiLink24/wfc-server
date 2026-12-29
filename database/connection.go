package database

import (
	"context"
	"fmt"
	"sync"
	"wwfc/common"

	"github.com/jackc/pgx/v4/pgxpool"
)

type sharedPool struct {
	pool *pgxpool.Pool
	refs int
}

var (
	sharedPoolsMu sync.Mutex
	sharedPools   = make(map[string]*sharedPool)
)

type Connection struct {
	pool *pgxpool.Pool
	ctx  context.Context
	dsn  string
}

func Start(config common.Config) Connection {
	dbString := fmt.Sprintf("postgres://%s:%s@%s/%s", config.Username, config.Password, config.DatabaseAddress, config.DatabaseName)
	ctx := context.Background()

	sharedPoolsMu.Lock()
	defer sharedPoolsMu.Unlock()

	if sp, ok := sharedPools[dbString]; ok {
		sp.refs++
		return Connection{
			pool: sp.pool,
			ctx:  ctx,
			dsn:  dbString,
		}
	}

	dbConf, err := pgxpool.ParseConfig(dbString)
	if err != nil {
		panic(err)
	}

	pool, err := pgxpool.ConnectConfig(ctx, dbConf)
	if err != nil {
		panic(err)
	}

	sharedPools[dbString] = &sharedPool{pool: pool, refs: 1}
	return Connection{
		pool: pool,
		ctx:  ctx,
		dsn:  dbString,
	}
}

func (c *Connection) Close() {
	if c == nil || c.pool == nil {
		return
	}

	sharedPoolsMu.Lock()
	sp, ok := sharedPools[c.dsn]
	if ok && sp.pool == c.pool {
		sp.refs--
		if sp.refs <= 0 {
			delete(sharedPools, c.dsn)
			sharedPoolsMu.Unlock()
			c.pool.Close()
			c.pool = nil
			return
		}
		sharedPoolsMu.Unlock()
		c.pool = nil
		return
	}
	sharedPoolsMu.Unlock()

	c.pool.Close()
	c.pool = nil
}
