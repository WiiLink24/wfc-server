package database

func (c *Connection) UpdateTables() {
	_, _ = c.pool.Exec(c.ctx, `

	ALTER TABLE ONLY public.users
		ADD IF NOT EXISTS last_ip_address character varying DEFAULT ''::character varying,
		ADD IF NOT EXISTS last_ingamesn character varying DEFAULT ''::character varying,
		ADD IF NOT EXISTS has_ban boolean DEFAULT false,
		ADD IF NOT EXISTS ban_issued timestamp without time zone,
		ADD IF NOT EXISTS ban_expires timestamp without time zone,
		ADD IF NOT EXISTS ban_reason character varying,
		ADD IF NOT EXISTS ban_reason_hidden character varying,
		ADD IF NOT EXISTS ban_moderator character varying,
		ADD IF NOT EXISTS ban_tos boolean,
		ADD IF NOT EXISTS open_host boolean DEFAULT false,
		ADD IF NOT EXISTS allow_default_keys boolean DEFAULT false;
	`)

	_, _ = c.pool.Exec(c.ctx, `

	DO $$ 
	BEGIN
    	IF (SELECT data_type FROM information_schema.columns WHERE table_name='users' AND column_name='ng_device_id') != 'ARRAY' THEN
        	ALTER TABLE public.users
            	ALTER COLUMN ng_device_id TYPE bigint[] using array[ng_device_id];
    	END IF;
	END $$;

	`)

	_, _ = c.pool.Exec(c.ctx, `

	ALTER TABLE ONLY public.mario_kart_wii_sake
        ADD IF NOT EXISTS id serial PRIMARY KEY,
		ADD IF NOT EXISTS upload_time timestamp without time zone;
	
	`)

	// Performance indexes for login/ban lookups, MKW leaderboards/ghosts, and Sake queries.
	indexes := []string{
		`CREATE INDEX IF NOT EXISTS idx_users_user_id_gsbrcd ON public.users (user_id, gsbrcd)`,
		`CREATE INDEX IF NOT EXISTS idx_users_ng_device_id_gin ON public.users USING gin (ng_device_id) WHERE allow_default_keys = false`,
		`CREATE INDEX IF NOT EXISTS idx_users_has_ban_last_ip ON public.users (last_ip_address) WHERE has_ban = true`,
		`CREATE INDEX IF NOT EXISTS idx_users_has_ban_profile_id ON public.users (profile_id) WHERE has_ban = true`,
		`CREATE INDEX IF NOT EXISTS idx_mkw_sake_course_score ON public.mario_kart_wii_sake (courseid, score ASC)`,
		`CREATE INDEX IF NOT EXISTS idx_mkw_sake_region_course_score ON public.mario_kart_wii_sake (regionid, courseid, score ASC)`,
		`CREATE INDEX IF NOT EXISTS idx_sake_records_game_table_owner ON public.sake_records (game_id, table_id, owner_id)`,
		`CREATE INDEX IF NOT EXISTS idx_sake_records_owner_id ON public.sake_records (owner_id)`,
	}
	for _, stmt := range indexes {
		_, _ = c.pool.Exec(c.ctx, stmt)
	}
}
