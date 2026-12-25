package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/testenv"
)

func isolateRefreshes(t *testing.T) {
	t.Helper()
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	for _, v := range agentenv.Vars {
		t.Setenv(v, "")
	}
	reset := func() {
		keyBalanceCache.Lock()
		keyBalanceCache.data, keyBalanceCache.at = nil, time.Time{}
		keyBalanceCache.Unlock()
		planQuotaCache.Lock()
		planQuotaCache.data, planQuotaCache.at = nil, time.Time{}
		planQuotaCache.Unlock()
		subscriptionUsageCache.Lock()
		subscriptionUsageCache.data, subscriptionUsageCache.at, subscriptionUsageCache.asked = nil, time.Time{}, false
		subscriptionUsageCache.Unlock()
		lastQuotas.Lock()
		lastQuotas.m, lastQuotas.loaded = nil, false
		lastQuotas.Unlock()
		loginUsageCache.Lock()
		loginUsageCache.m, loginUsageCache.pending = nil, nil
		loginUsageCache.Unlock()
		ForgetKeptCardsForTest()
		plugin.ForgetLoads()
	}
	reset()
	t.Cleanup(reset)
}

func waitRefresh(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("usage request did not finish")
	}
}

// The whole-page read starts first but its spare-key response arrives
// after the card's refresh. It must keep that card's new figure while
// still updating the other cards, including in the response to its caller.
func TestRefreshUsageKeepsNewerKeyReading(t *testing.T) {
	for _, kind := range []string{"balance", "plan"} {
		for _, older := range []struct {
			name           string
			whole, refused bool
		}{
			{"whole page", true, false},
			{"same card", false, false},
			{"whole page error", true, true},
			{"same card error", false, true},
		} {
			t.Run(kind+"/"+older.name, func(t *testing.T) {
				isolateRefreshes(t)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				arrived, release := make(chan struct{}), make(chan struct{})
				var once sync.Once
				var mu sync.Mutex
				calls := map[string]int{}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					key := r.Header.Get("Authorization")
					mu.Lock()
					calls[key]++
					n := calls[key]
					mu.Unlock()
					value := 0
					switch key {
					case "Bearer sk-one":
						value = 100
						if n > 1 {
							value = 90
						}
					case "Bearer sk-other":
						value = 50
						if n > 1 {
							value = 40
						}
					case "Bearer sk-two":
						value = 25
						if n == 2 {
							close(arrived)
							<-release
							if older.refused {
								w.WriteHeader(http.StatusUnauthorized)
								return
							}
						} else if n == 3 {
							value = 10
						} else if n > 3 {
							w.WriteHeader(http.StatusServiceUnavailable)
							return
						}
					}
					if kind == "balance" {
						fmt.Fprintf(w, `{"data":{"total_available":%d}}`, value*500000)
					} else {
						fmt.Fprintf(w, `{"usage":{"rolling":{"percent":%d}}}`, value)
					}
				}))
				t.Cleanup(srv.Close)
				read := KeyBalances
				expire := func() {
					keyBalanceCache.Lock()
					keyBalanceCache.at = time.Time{}
					keyBalanceCache.Unlock()
				}
				if kind == "plan" {
					oldTransport := http.DefaultClient.Transport
					http.DefaultClient.Transport = rewrite{srv}
					t.Cleanup(func() { http.DefaultClient.Transport = oldTransport })
					read = PlanQuotas
					expire = func() {
						planQuotaCache.Lock()
						planQuotaCache.at = time.Time{}
						planQuotaCache.Unlock()
					}
				}
				for _, p := range []Provider{
					{ID: "relay", Name: "Relay", Key: "sk-one", KeyName: "main", Keys: []KeyAccount{{Name: "spare", Key: "sk-two"}}},
					{ID: "other", Name: "Other", Key: "sk-other"},
				} {
					p.Chat = "https://opencode.ai/zen/go/v1"
					if kind == "balance" {
						p.Chat, p.BalanceURL, p.BalancePath = srv.URL+"/v1", srv.URL+"/balance", "$data.total_available / 500000"
					}
					if err := Save(p); err != nil {
						t.Fatal(err)
					}
				}
				assertCards := func(got []SubscriptionQuota, main, spare, other int) {
					t.Helper()
					want := map[string]int{"relay/main": main, "relay/spare": spare, "other/": other}
					for _, q := range got {
						key := q.Provider + "/" + q.User
						value := "$" + strconv.Itoa(want[key]) + ".00"
						actual := q.Balance
						if kind == "plan" {
							value = strconv.Itoa(want[key])
							if len(q.Windows) == 1 {
								actual = strconv.FormatFloat(q.Windows[0].Used, 'f', -1, 64)
							}
						}
						if _, ok := want[key]; !ok || q.Error != "" || actual != value {
							t.Errorf("card %s = %+v, want %s", key, q, value)
						}
						delete(want, key)
					}
					if len(want) > 0 {
						t.Errorf("missing cards: %v", want)
					}
				}
				assertCards(read(ctx), 100, 25, 50)
				if older.whole {
					expire()
				}
				var got []SubscriptionQuota
				done := make(chan struct{})
				go func() {
					if older.whole {
						got = read(ctx)
					} else {
						RefreshUsage(ctx, "relay", "spare")
					}
					close(done)
				}()
				t.Cleanup(func() {
					once.Do(func() { close(release) })
					<-done
				})
				waitRefresh(t, arrived)
				RefreshUsage(ctx, "relay", "Spare")
				once.Do(func() { close(release) })
				waitRefresh(t, done)
				if older.whole {
					assertCards(got, 90, 10, 40)
					assertCards(read(ctx), 90, 10, 40)
				} else {
					assertCards(read(ctx), 100, 10, 50)
				}
				// The late response must not corrupt quotas.json either: a
				// subsequent 503, after restarting its cache, uses the new value.
				lastQuotas.Lock()
				lastQuotas.m, lastQuotas.loaded = nil, false
				lastQuotas.Unlock()
				expire()
				assertCards(read(ctx), 90, 10, 40)
			})
		}
	}
}

func TestRefreshUsageKeepsNewerSubscription(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(fmt.Sprintf("late error=%t", refused), func(t *testing.T) {
			isolateRefreshes(t)
			bun := testenv.Bun(t)
			claudeHome(t)
			t.Setenv("MAGPIE_BUN", bun)
			t.Cleanup(plugin.Settle)
			arrived, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			var mu sync.Mutex
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls++
				n := calls
				mu.Unlock()
				value := 80
				if n == 1 {
					value = 20
					close(arrived)
					<-release
					if refused {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
				} else if n > 2 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				fmt.Fprintf(w, `{"plan":"Fake Pro","windows":[{"name":"5 hours","used":%d,"span":18000}]}`, value)
			}))
			t.Cleanup(srv.Close)
			t.Setenv("FAKE_USAGE", srv.URL)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
			if _, err := plugin.Add(ctx, abs); err != nil {
				t.Fatal(err)
			}
			key, err := plugin.Import(ctx, "fakeco", map[string]any{
				"type": "oauth", "refresh": "r-ok", "access": "a", "expires": 9e15, "accountId": "me@example.com",
			})
			if err != nil {
				t.Fatal(err)
			}
			saveLogins(t, savedLogin{Agent: "plugin:fakeco", User: "me@example.com", Home: key, On: true})
			if _, err := plugin.Providers(ctx); err != nil {
				t.Fatal(err)
			}
			c := &subscriptionUsageCache
			c.Lock()
			c.data = []SubscriptionQuota{{Provider: "fakeco", Name: "FakeCo", User: "me@example.com", Windows: []QuotaWindow{{Used: 10}}}}
			c.Unlock()
			SubscriptionUsage(ctx)
			c.Lock()
			done := c.pending
			c.Unlock()
			t.Cleanup(func() {
				once.Do(func() { close(release) })
				<-done
			})
			waitRefresh(t, arrived)
			RefreshUsage(ctx, "fakeco", "me@example.com")
			once.Do(func() { close(release) })
			waitRefresh(t, done)
			got := SubscriptionUsage(ctx)
			if len(got) != 1 || got[0].Error != "" || got[0].Provider != "fakeco" || len(got[0].Windows) != 1 || got[0].Windows[0].Used != 80 {
				t.Fatalf("after late subscription response: %+v, want 80%%", got)
			}
			lastQuotas.Lock()
			lastQuotas.m, lastQuotas.loaded = nil, false
			lastQuotas.Unlock()
			c.Lock()
			c.at, c.asked = time.Time{}, true
			c.Unlock()
			got = SubscriptionUsage(ctx)
			if len(got) != 1 || got[0].Error != "" || got[0].Provider != "fakeco" || len(got[0].Windows) != 1 || got[0].Windows[0].Used != 80 || got[0].AsOf == nil {
				t.Fatalf("subscription fallback: %+v, want saved 80%%", got)
			}
		})
	}
}
