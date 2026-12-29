package filter

import (
	"strconv"
	"sync"
	"wwfc/common"
)

type opKind uint8

const (
	opEqStr opKind = iota
	opNeqStr
	opEqRK
	opAlwaysTrue
	opLtInt
	opLeInt
	opGtInt
	opGeInt
	opLike
)

type hotFieldID uint8

const (
	fldMap hotFieldID = iota
	fldGameName
	fldDWCPID
	fldDWCMver
	fldDWCMtype
	fldDWCHostState
	fldDWCSuspend
	fldMaxPlayers
	fldNumPlayers
	fldRK
	fldP
	fldDWCMresv
)

var hotFieldIDs = map[string]hotFieldID{
	"gamename":      fldGameName,
	"dwc_pid":       fldDWCPID,
	"dwc_mver":      fldDWCMver,
	"dwc_mtype":     fldDWCMtype,
	"dwc_hoststate": fldDWCHostState,
	"dwc_suspend":   fldDWCSuspend,
	"maxplayers":    fldMaxPlayers,
	"numplayers":    fldNumPlayers,
	"rk":            fldRK,
	"p":             fldP,
	"dwc_mresv":     fldDWCMresv,
}

// HotFields holds pre-extracted immutable GameSpy/DWC matchmaking fields so
// CompiledFilter.MatchHot avoids map hashing and integer parsing on hot paths.
type HotFields struct {
	Data                                               map[string]string
	GameName, DWCPID, DWCMver, DWCMtype                string
	DWCHostState, DWCSuspend, MaxPlayers               string
	NumPlayers, RKNorm, P, DWCMresv                    string
	MaxPlayersInt, NumPlayersInt                       int64
	HasMaxPlayers, HasNumPlayers, DeviceAuth, HasJoinIndex bool
}

// FillHotFields extracts HotFields from an immutable map m.
func FillHotFields(m map[string]string) *HotFields {
	game := m["gamename"]
	rk := m["rk"]
	if game == "mariokartwii" {
		rk = common.NormalizeMKWRK(rk)
	}
	mp := m["maxplayers"]
	mpInt, mpErr := strconv.ParseInt(mp, 10, 64)
	np := m["numplayers"]
	npInt, npErr := strconv.ParseInt(np, 10, 64)
	return &HotFields{
		Data:          m,
		GameName:      game,
		DWCPID:        m["dwc_pid"],
		DWCMver:       m["dwc_mver"],
		DWCMtype:      m["dwc_mtype"],
		DWCHostState:  m["dwc_hoststate"],
		DWCSuspend:    m["dwc_suspend"],
		MaxPlayers:    mp,
		NumPlayers:    np,
		RKNorm:        rk,
		P:             m["p"],
		DWCMresv:      m["dwc_mresv"],
		MaxPlayersInt: mpInt,
		HasMaxPlayers: mpErr == nil,
		NumPlayersInt: npInt,
		HasNumPlayers: npErr == nil,
		DeviceAuth:    m["+deviceauth"] == "1",
		HasJoinIndex:  m["+joinindex"] != "",
	}
}

func (h *HotFields) getStr(id hotFieldID, key string) string {
	switch id {
	case fldGameName:
		return h.GameName
	case fldDWCPID:
		return h.DWCPID
	case fldDWCMver:
		return h.DWCMver
	case fldDWCMtype:
		return h.DWCMtype
	case fldDWCHostState:
		return h.DWCHostState
	case fldDWCSuspend:
		return h.DWCSuspend
	case fldMaxPlayers:
		return h.MaxPlayers
	case fldNumPlayers:
		return h.NumPlayers
	case fldRK:
		return h.RKNorm
	case fldP:
		return h.P
	case fldDWCMresv:
		return h.DWCMresv
	default:
		return h.Data[key]
	}
}

func (h *HotFields) getInt(id hotFieldID, key string) int64 {
	if id == fldNumPlayers && h.HasNumPlayers {
		return h.NumPlayersInt
	}
	if id == fldMaxPlayers && h.HasMaxPlayers {
		return h.MaxPlayersInt
	}
	v, err := strconv.ParseInt(h.getStr(id, key), 10, 64)
	if err != nil {
		panic(err)
	}
	return v
}

type compiledClause struct {
	kind       opKind
	fieldID    hotFieldID
	rhsFieldID hotFieldID
	key        string
	strVal     string
	intVal     int64
	rhsKey     string
}

// CompiledFilter evaluates a parsed AST with zero interface switches or recursion
// for standard AND-conjunctions of comparisons (falling back to EvalFast otherwise).
type CompiledFilter struct {
	Tree      *TreeNode
	clauses   []compiledClause
	queryGame string
	rkFilter  string
	fast      bool
}

// RKFilter returns a literal rk equality value extracted from top-level AND
// conjunctions (empty if absent), safe for exact secondary-index bucketing.
func (cf *CompiledFilter) RKFilter() string { return cf.rkFilter }

const parseCacheLimit = 512

type compiledCacheKey struct{ expr, queryGame string }

var (
	compiledCacheMu sync.RWMutex
	compiledCache   = make(map[compiledCacheKey]*CompiledFilter, 64)
)

// MatchHot evaluates the compiled filter against pre-extracted HotFields.
func (cf *CompiledFilter) MatchHot(h *HotFields) bool {
	if !cf.fast {
		return EvalFast(cf.Tree, h.Data, cf.queryGame) != 0
	}
	for i := range cf.clauses {
		c := &cf.clauses[i]
		switch c.kind {
		case opAlwaysTrue:
		case opEqStr, opNeqStr:
			rhs := c.strVal
			if c.rhsKey != "" {
				rhs = h.getStr(c.rhsFieldID, c.rhsKey)
			}
			eq := h.getStr(c.fieldID, c.key) == rhs
			if (c.kind == opEqStr) != eq {
				return false
			}
		case opEqRK:
			if h.RKNorm != c.strVal {
				return false
			}
		case opLtInt, opLeInt, opGtInt, opGeInt:
			lv, rv := h.getInt(c.fieldID, c.key), c.intVal
			if c.rhsKey != "" {
				rv = h.getInt(c.rhsFieldID, c.rhsKey)
			}
			if (c.kind == opLtInt && !(lv < rv)) ||
				(c.kind == opLeInt && !(lv <= rv)) ||
				(c.kind == opGtInt && !(lv > rv)) ||
				(c.kind == opGeInt && !(lv >= rv)) {
				return false
			}
		case opLike:
			rhs := c.strVal
			if c.rhsKey != "" {
				rhs = h.getStr(c.rhsFieldID, c.rhsKey)
			}
			if !matchSQLLike(h.getStr(c.fieldID, c.key), rhs) {
				return false
			}
		}
	}
	return true
}

func CompileFilter(tree *TreeNode, queryGame string) *CompiledFilter {
	cf := &CompiledFilter{Tree: tree, queryGame: queryGame}
	cf.fast = collectAndClauses(tree, cf)
	return cf
}

func collectAndClauses(node *TreeNode, cf *CompiledFilter) bool {
	if node == nil {
		return false
	}
	switch v := node.Value.(type) {
	case *EmptyToken:
		return len(node.items) == 1 && collectAndClauses(node.items[0], cf)
	case *GroupToken:
		return (v.GroupType == "()" || v.GroupType == "") && len(node.items) == 1 && collectAndClauses(node.items[0], cf)
	case *OperatorToken:
		if v.lowerOp == "and" || v.lowerOp == "&&" {
			if len(node.items) < 2 {
				return false
			}
			for _, child := range node.items {
				if !collectAndClauses(child, cf) {
					return false
				}
			}
			return true
		}
		if len(node.items) == 2 {
			return compileBinaryClause(v.lowerOp, node.items[0], node.items[1], cf)
		}
	}
	return false
}

func compileBinaryClause(op string, lhs, rhs *TreeNode, cf *CompiledFilter) bool {
	id, ok := lhs.Value.(*IdentityToken)
	if !ok {
		return false
	}
	if cf.queryGame == "mariokartwii" && (id.Name == "ev" || id.Name == "eb") &&
		(op == "<" || op == "<=" || op == ">" || op == ">=") {
		cf.clauses = append(cf.clauses, compiledClause{kind: opAlwaysTrue})
		return true
	}

	var strVal, rhsKey string
	var intVal int64
	hasInt := false
	switch rv := rhs.Value.(type) {
	case *NumberToken:
		strVal, intVal, hasInt = rv.str, rv.Value, true
	case *TextToken:
		strVal = rv.Text
	case *IdentityToken:
		rhsKey = rv.Name
	default:
		return false
	}

	c := compiledClause{key: id.Name, fieldID: hotFieldIDs[id.Name], strVal: strVal, intVal: intVal, rhsKey: rhsKey, rhsFieldID: hotFieldIDs[rhsKey]}
	switch op {
	case "=", "==":
		c.kind = opEqStr
		if id.Name == "rk" && rhsKey == "" {
			if cf.rkFilter == "" {
				cf.rkFilter = strVal
			}
			if cf.queryGame == "mariokartwii" {
				c.kind, c.strVal = opEqRK, common.NormalizeMKWRK(strVal)
			}
		}
	case "!=":
		c.kind = opNeqStr
	case "<", "<=", ">", ">=":
		if rhsKey == "" && !hasInt {
			v, err := strconv.ParseInt(strVal, 10, 64)
			if err != nil {
				return false
			}
			c.intVal = v
		}
		switch op {
		case "<":
			c.kind = opLtInt
		case "<=":
			c.kind = opLeInt
		case ">":
			c.kind = opGtInt
		case ">=":
			c.kind = opGeInt
		}
	case "like":
		c.kind = opLike
	default:
		return false
	}
	cf.clauses = append(cf.clauses, c)
	return true
}

// ParseCachedCompiled parses and compiles input with a bounded cache.
func ParseCachedCompiled(input, queryGame string) (*CompiledFilter, error) {
	key := compiledCacheKey{expr: input, queryGame: queryGame}
	compiledCacheMu.RLock()
	cf := compiledCache[key]
	compiledCacheMu.RUnlock()
	if cf != nil {
		return cf, nil
	}
	tree, err := Parse(input)
	if err != nil {
		return nil, err
	}
	cf = CompileFilter(tree, queryGame)
	compiledCacheMu.Lock()
	if len(compiledCache) >= parseCacheLimit {
		clear(compiledCache)
	}
	compiledCache[key] = cf
	compiledCacheMu.Unlock()
	return cf, nil
}
