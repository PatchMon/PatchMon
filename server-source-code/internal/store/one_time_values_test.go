package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

// Runs against miniredis, or a real server when PATCHMON_TEST_REDIS_ADDR is set.
func TestOneTimeValuesAreTakenOnce(t *testing.T) {
	addr := os.Getenv("PATCHMON_TEST_REDIS_ADDR")
	if addr == "" {
		addr = miniredis.RunT(t).Addr()
	}
	client := redis.NewClient(&redis.Options{Addr: addr, PoolSize: 32})
	t.Cleanup(func() { _ = client.Close() })
	rdb := &hostctx.RedisResolver{Default: client}
	ctx := context.Background()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AI_ENCRYPTION_KEY", strings.Repeat("5e", 32))
	enc, err := util.NewEncryption()
	if err != nil {
		t.Fatal(err)
	}

	bootstrap := NewBootstrapStore(rdb, enc)
	oidc := NewOidcSessionStore(rdb)
	discord := NewDiscordSessionStore(rdb)
	pending := NewPortalHandoffStore(rdb)
	for name, tc := range map[string]struct {
		create func(i string) (string, error)
		take   func(v string) bool
	}{
		"bootstrap token": {
			func(string) (string, error) { return bootstrap.GenerateToken(ctx, "id1", "key1") },
			func(v string) bool {
				id, key, ok := bootstrap.ConsumeToken(ctx, v)
				return ok && id == "id1" && key == "key1"
			},
		},
		"OIDC state": {
			func(i string) (string, error) { return i, oidc.Store(ctx, i, &OidcSessionData{State: i}, time.Minute) },
			func(v string) bool { d, err := oidc.GetAndDelete(ctx, v); return err == nil && d.State == v },
		},
		"OIDC ID token": {
			func(i string) (string, error) { return i, oidc.StoreIDToken(ctx, i, "token") },
			func(v string) bool { d, err := oidc.GetAndDeleteIDToken(ctx, v); return err == nil && d == "token" },
		},
		"OIDC pending link": {
			func(i string) (string, error) {
				return i, oidc.StorePendingLink(ctx, i, &OidcPendingLink{}, time.Minute)
			},
			func(v string) bool { won, err := oidc.ConsumePendingLink(ctx, v); return err == nil && won },
		},
		"Discord state": {
			func(i string) (string, error) {
				return i, discord.Store(ctx, i, &DiscordSessionData{}, time.Minute)
			},
			func(v string) bool { _, err := discord.GetAndDelete(ctx, v); return err == nil },
		},
		"portal state": {
			func(i string) (string, error) { return i, pending.CreateState(ctx, i, time.Minute) },
			func(v string) bool { won, err := pending.ConsumeState(ctx, v); return err == nil && won },
		},
		"SSH ticket": {
			func(string) (string, error) { return NewSshTicketStore(rdb).CreateTicket(ctx, "u", "s", "h") },
			func(v string) bool { _, _, err := NewSshTicketStore(rdb).ConsumeTicket(ctx, v, "h"); return err == nil },
		},
		"pending sign-in": {
			func(string) (string, error) { return NewPendingLoginStore(rdb).Create(ctx, &models.User{ID: "u"}) },
			func(v string) bool {
				p, err := NewPendingLoginStore(rdb).Consume(ctx, v)
				return err == nil && p.UserID == "u"
			},
		},
		"account link state": {
			func(i string) (string, error) {
				return i, pending.CreateAccountLinkState(ctx, i, AccountLinkState{UserID: "u"}, time.Minute)
			},
			func(v string) bool { s, err := pending.ConsumeAccountLinkState(ctx, v); return err == nil && s != nil },
		},
	} {
		t.Run(name, func(t *testing.T) {
			for range 200 {
				v, err := tc.create(uuid.NewString())
				if err != nil {
					t.Fatal(err)
				}
				var wins atomic.Int32
				var wg sync.WaitGroup
				start := make(chan struct{})
				for range 10 {
					wg.Go(func() {
						<-start
						if tc.take(v) {
							wins.Add(1)
						}
					})
				}
				close(start)
				wg.Wait()
				if tc.take(v) {
					t.Fatal("the value was still there afterwards")
				}
				if n := wins.Load(); n != 1 {
					t.Fatalf("%d of 10 parallel requests got the value, want exactly 1", n)
				}
			}
		})
	}
}

func TestTakeOnceMissingKeyIsNil(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	if v, err := takeOnce(context.Background(), client, "none"); v != "" || !errors.Is(err, redis.Nil) {
		t.Errorf("got %q, %v, want redis.Nil", v, err)
	}
}
