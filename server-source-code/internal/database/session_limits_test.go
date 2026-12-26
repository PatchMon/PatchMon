package database

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestContextConnectionsLiveAsLongAsTheCacheTime(t *testing.T) {
	for minutes, want := range map[int]time.Duration{-1: 10 * time.Minute, 0: 10 * time.Minute, 5: 5 * time.Minute, 10: 10 * time.Minute, 60: time.Hour} {
		cfg, err := pgxpool.ParseConfig("postgres://u@h/d")
		if err != nil {
			t.Fatal(err)
		}
		limitContextConns(cfg, &config.Config{HostCacheTTLMin: minutes})
		if cfg.MaxConnLifetime != want || cfg.MaxConnLifetimeJitter != want/5 || cfg.MaxConnIdleTime != 5*time.Minute {
			t.Errorf("cache time %d min: lifetime %s + %s, idle %s; want %s", minutes, cfg.MaxConnLifetime, cfg.MaxConnLifetimeJitter, cfg.MaxConnIdleTime, want)
		}
	}
}
