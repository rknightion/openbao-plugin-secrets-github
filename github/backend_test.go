package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/v3/assert"

	"github.com/hashicorp/go-hclog"
	is "gotest.tools/v3/assert/cmp"
)

func TestFactory(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		conf *logical.BackendConfig
		err  error
	}{
		{
			name: "HappyPath",
			conf: &logical.BackendConfig{},
		},
		{
			name: "NilConfig",
			err:  errBackendConfigNil,
		},
	}

	for _, tc := range cases {

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			backend, err := Factory(context.Background(), tc.conf)

			if tc.err != nil {
				assert.Assert(t, is.Nil(backend))
				assert.Error(t, err, tc.err.Error())
			} else {
				assert.Assert(t, is.Nil(err))
			}
		})
	}
}

func TestBackend_SpecialPaths(t *testing.T) {
	t.Parallel()

	t.Run("SealWrapStorage", func(t *testing.T) {
		t.Parallel()

		b, _ := testBackend(t)

		sp := b.SpecialPaths()
		assert.Assert(t, sp != nil)
		assert.Assert(t, is.Contains(sp.SealWrapStorage, pathPatternConfig))
	})

	t.Run("Unauthenticated", func(t *testing.T) {
		t.Parallel()

		b, _ := testBackend(t)

		sp := b.SpecialPaths()
		assert.Assert(t, sp != nil)
		assert.DeepEqual(t, sp.Unauthenticated, []string{pathPatternInfo, pathPatternMetrics})
	})
}

func TestBackend_PathDiscovery(t *testing.T) {
	t.Parallel()

	t.Run("PermissionSetJSON", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Operation: logical.HelpOperation,
			Path:      "permissionset/example",
			Storage:   storage,
		})
		assert.NilError(t, err)
		assert.Assert(t, resp != nil)

		help, ok := resp.Data["help"].(string)
		assert.Assert(t, ok)
		_, sample, ok := strings.Cut(help, "\n{\n")
		assert.Assert(t, ok, "permission set help has no sample JSON object")
		sample, _, ok = strings.Cut(sample, "\n}")
		assert.Assert(t, ok, "permission set help has no closing brace for its sample JSON object")
		if !json.Valid([]byte("{\n" + sample + "\n}")) {
			t.Fatal("permission set help sample is not valid JSON")
		}
	})

	t.Run("InstallationsOpenAPI", func(t *testing.T) {
		t.Parallel()

		b, storage := testBackend(t)
		// Root help expects the plugin environment supplied by OpenBao.
		b.System().(*logical.StaticSystemView).PluginEnvironment = &logical.PluginEnvironment{}
		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Operation: logical.HelpOperation,
			Storage:   storage,
		})
		assert.NilError(t, err)
		assert.Assert(t, resp != nil)

		doc, ok := resp.Data["openapi"].(*framework.OASDocument)
		assert.Assert(t, ok)
		path := doc.Paths["/installations"]
		assert.Assert(t, path != nil && path.Get != nil, "OpenAPI lacks GET /installations")

		// Path-level parameters apply to the GET operation as well.
		i := slices.IndexFunc(path.Parameters, func(p framework.OASParameter) bool { return p.Name == "detailed" })
		if i < 0 {
			t.Fatal("OpenAPI GET /installations lacks the detailed parameter")
		}
		param := path.Parameters[i]
		assert.Equal(t, param.In, "query")
		assert.Equal(t, param.Required, false)
		assert.Assert(t, param.Schema != nil)
		assert.Equal(t, param.Schema.Type, "boolean")
		assert.Equal(t, param.Schema.Default, false)
	})
}

type failVerb int

const (
	failVerbRead failVerb = iota
	failVerbPut
	failVerbList
	failVerbDelete
)

// testBackend creates a new isolated instance of the backend for testing.
// failVerbs can be used to have the underlying storage report failures.
func testBackend(t *testing.T, fvs ...failVerb) (*backend, logical.Storage) {
	t.Helper()

	storageView := new(logical.InmemStorage)
	for _, fv := range fvs {
		switch fv {
		case failVerbRead:
			storageView.Underlying().FailGet(true)
		case failVerbPut:
			storageView.Underlying().FailPut(true)
		case failVerbList:
			storageView.Underlying().FailList(true)
		case failVerbDelete:
			storageView.Underlying().FailDelete(true)
		}
	}

	config := logical.TestBackendConfig()
	config.StorageView = storageView
	config.Logger = hclog.NewNullLogger()

	b, err := Factory(context.Background(), config)
	assert.NilError(t, err)

	testBackend := b.(*backend)
	testBackend.allowInsecureHTTP = false

	return testBackend, config.StorageView
}

func TestBackend_Config(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		new         []byte
		exp         *Config
		failStorage []failVerb
		err         error
	}{
		{
			name: "Empty",
			exp:  NewConfig(),
		},
		{
			name: "HappyPath",
			new: []byte(fmt.Sprintf(`{"%s":%d}`,
				keyAppID, testAppID1)),
			exp: &Config{
				AppID:   testAppID1,
				BaseURL: githubPublicAPI,
			},
		},
		{
			name:        "FailedStorage",
			failStorage: []failVerb{failVerbRead, failVerbPut, failVerbList, failVerbDelete},
			err:         errConfRetrieval,
		},
		{
			name: "FailedUnmarshal",
			new:  []byte(`{bustedJSON`),
			err:  errConfUnmarshal,
		},
	}

	for _, tc := range cases {

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			b, storage := testBackend(t, tc.failStorage...)

			if tc.new != nil {
				assert.NilError(t, storage.Put(context.Background(), &logical.StorageEntry{
					Key:   pathPatternConfig,
					Value: tc.new,
				}))
			}

			c, err := b.Config(context.Background(), storage)
			if tc.err != nil {
				assert.ErrorContains(t, err, tc.err.Error())
			} else {
				assert.NilError(t, err)
			}

			assert.DeepEqual(t, c, tc.exp)
		})
	}
}

func TestBackend_Client(t *testing.T) {
	t.Parallel()

	t.Run("AllowConcurrentReads", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.Assert(t, entry != nil)
		assert.NilError(t, storage.Put(ctx, entry))

		_, closer1, err := b.Client(ctx, storage)
		assert.NilError(t, err)
		defer closer1()

		doneCh := make(chan struct{})
		go func() {
			_, closer2, err := b.Client(context.Background(), storage)
			assert.NilError(t, err)
			defer closer2()
			close(doneCh)
		}()

		select {
		case <-doneCh:
		case <-time.After(1 * time.Second):
			t.Errorf("client was not available")
		}
	})

	t.Run("ReusesExisting", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.Assert(t, entry != nil)
		assert.NilError(t, storage.Put(ctx, entry))

		client1, closer1, err := b.Client(ctx, storage)
		assert.NilError(t, err)
		defer closer1()

		client2, closer2, err := b.Client(ctx, storage)
		assert.NilError(t, err)
		defer closer2()

		// NOTE: actually checking equality here.
		assert.Equal(t, client1, client2)
	})

	t.Run("ConcurrentInvalidate", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.Assert(t, entry != nil)
		assert.NilError(t, storage.Put(ctx, entry))

		// Invalidate the client continuously while callers acquire it.
		// Client must never return a nil client or closer alongside a nil error.
		var (
			clients    sync.WaitGroup
			nils       atomic.Int64
			nilClosers atomic.Int64
			stop       = make(chan struct{})
			stopped    = make(chan struct{})
		)

		go func() {
			defer close(stopped)

			for {
				select {
				case <-stop:
					return
				default:
					b.Invalidate(ctx, pathPatternConfig)
					runtime.Gosched()
				}
			}
		}()

		for range 8 {
			clients.Add(1)

			go func() {
				defer clients.Done()

				for range 500 {
					client, closer, err := b.Client(ctx, storage)
					if err != nil {
						t.Error(err)

						return
					}

					if client == nil {
						nils.Add(1)
					} else if client.AppID != testAppID1 {
						t.Errorf("unexpected app_id: got %d, want %d", client.AppID, testAppID1)

						if closer != nil {
							closer()
						}

						return
					}

					if closer == nil {
						nilClosers.Add(1)
					} else {
						closer()
					}
				}
			}()
		}

		clients.Wait()
		close(stop)
		<-stopped

		assert.Equal(t, nils.Load(), int64(0))
		assert.Equal(t, nilClosers.Load(), int64(0))
	})

	t.Run("ConcurrentCleanAndInvalidate", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		b, storage := testBackend(t)
		assert.Assert(t, b.Clean != nil)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.Assert(t, entry != nil)
		assert.NilError(t, storage.Put(ctx, entry))

		var (
			clients    sync.WaitGroup
			nils       atomic.Int64
			nilClosers atomic.Int64
			stop       = make(chan struct{})
			stopped    = make(chan struct{})
		)

		go func() {
			defer close(stopped)

			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
					if i%2 == 0 {
						b.Cleanup(ctx)
					} else {
						b.Invalidate(ctx, pathPatternConfig)
					}

					runtime.Gosched()
				}
			}
		}()

		for range 8 {
			clients.Add(1)

			go func() {
				defer clients.Done()

				for range 500 {
					client, closer, clientErr := b.Client(ctx, storage)
					if clientErr != nil {
						t.Error(clientErr)

						return
					}

					if client == nil {
						nils.Add(1)
					} else if client.AppID != testAppID1 {
						t.Errorf("unexpected app_id: got %d, want %d", client.AppID, testAppID1)

						if closer != nil {
							closer()
						}

						return
					}

					if closer == nil {
						nilClosers.Add(1)
					} else {
						closer()
					}
				}
			}()
		}

		clients.Wait()
		close(stop)
		<-stopped

		assert.Equal(t, nils.Load(), int64(0))
		assert.Equal(t, nilClosers.Load(), int64(0))
	})

	t.Run("ConcurrentConfigUpdate", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.Assert(t, entry != nil)
		assert.NilError(t, storage.Put(ctx, entry))

		// Exercise real config writes and deletes concurrently with Client().
		// Every call must return either a non-nil client with a closer or a
		// clean client-creation error when config has been deleted.
		var (
			clients    sync.WaitGroup
			nils       atomic.Int64
			nilClosers atomic.Int64
			stop       = make(chan struct{})
			stopped    = make(chan struct{})
		)

		go func() {
			defer close(stopped)

			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}

				var req *logical.Request
				switch i % 3 {
				case 0:
					req = &logical.Request{
						Storage:   storage,
						Operation: logical.UpdateOperation,
						Path:      pathPatternConfig,
						Data: map[string]any{
							keyAppID:   testAppID1,
							keyPrvKey:  testPrvKeyValid,
							keyBaseURL: testBaseURLValid,
						},
					}
				case 1:
					req = &logical.Request{
						Storage:   storage,
						Operation: logical.UpdateOperation,
						Path:      pathPatternConfig,
						Data: map[string]any{
							keyAppID:   testAppID2,
							keyPrvKey:  testPrvKeyValid,
							keyBaseURL: testBaseURLValid,
						},
					}
				case 2:
					req = &logical.Request{
						Storage:   storage,
						Operation: logical.DeleteOperation,
						Path:      pathPatternConfig,
					}
				}

				resp, reqErr := b.HandleRequest(ctx, req)
				if reqErr != nil {
					t.Errorf("unexpected config request error: %v", reqErr)

					return
				}

				if resp != nil && resp.IsError() {
					t.Errorf("unexpected config error response: %v", resp.Error())

					return
				}
			}
		}()

		for range 8 {
			clients.Add(1)

			go func() {
				defer clients.Done()

				for range 250 {
					client, closer, err := b.Client(ctx, storage)
					if err != nil {
						if !strings.Contains(err.Error(), errClientCreate.Error()) {
							t.Errorf("unexpected error: %v", err)

							return
						}

						if client != nil || closer != nil {
							t.Errorf("expected nil client and closer on error, got client=%v closer=%v", client != nil, closer != nil)

							return
						}

						continue
					}

					if client == nil {
						nils.Add(1)
					} else if client.AppID != testAppID1 && client.AppID != testAppID2 {
						t.Errorf("unexpected app_id: got %d, want %d or %d", client.AppID, testAppID1, testAppID2)

						if closer != nil {
							closer()
						}

						return
					}

					if closer == nil {
						nilClosers.Add(1)
					} else {
						closer()
					}
				}
			}()
		}

		clients.Wait()
		close(stop)
		<-stopped

		assert.Equal(t, nils.Load(), int64(0))
		assert.Equal(t, nilClosers.Load(), int64(0))
	})

	t.Run("NoStaleClientAfterInvalidate", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		for range 50 {
			b, storage := testBackend(t)

			entry1, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			})
			assert.NilError(t, err)
			assert.NilError(t, storage.Put(ctx, entry1))

			entry2, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
				AppID:   testAppID2,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			})
			assert.NilError(t, err)

			var (
				triggered atomic.Bool
				invDone   = make(chan struct{})
			)

			wrapped := &hookStorage{
				Storage: storage,
				onGet: func(ctx context.Context, key string) {
					if key != pathPatternConfig || !triggered.CompareAndSwap(false, true) {
						return
					}

					// Rotate config in storage while createClient still holds the
					// write lock, then race Invalidate right behind it.
					if putErr := storage.Put(ctx, entry2); putErr != nil {
						t.Error(putErr)
						close(invDone)

						return
					}

					go func() {
						defer close(invDone)

						b.Invalidate(ctx, pathPatternConfig)
					}()
				},
			}

			client1, closer1, err := b.Client(ctx, wrapped)
			assert.NilError(t, err)
			assert.Assert(t, client1 != nil)
			assert.Assert(t, closer1 != nil)

			// Invalidate must complete without waiting for the in-flight caller
			// holding closer1, and any client requested after Invalidate returns
			// must use the updated configuration.
			select {
			case <-invDone:
			case <-time.After(2 * time.Second):
				closer1()
				t.Fatal("timed out waiting for Invalidate while a client was in flight")
			}

			client2, closer2, err := b.Client(ctx, storage)
			assert.NilError(t, err)
			assert.Assert(t, client2 != nil)
			assert.Assert(t, closer2 != nil)
			assert.Equal(t, client2.AppID, testAppID2)

			closer2()
			closer1()
		}
	})

	t.Run("CloserIdempotent", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.NilError(t, storage.Put(ctx, entry))

		client, closer, err := b.Client(ctx, storage)
		assert.NilError(t, err)
		assert.Assert(t, client != nil)
		assert.Assert(t, closer != nil)

		closer()
		closer()

		assertCleanupReturns(t, b)
	})

	t.Run("CancelledContext", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.NilError(t, storage.Put(context.Background(), entry))

		client, closer, err := b.Client(ctx, storage)
		assert.Equal(t, err, context.Canceled)
		assert.Assert(t, is.Nil(client))
		assert.Assert(t, closer == nil)

		assertCleanupReturns(t, b)
	})

	t.Run("FailedStorage", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		b, storage := testBackend(t, failVerbRead)

		client, _, err := b.Client(ctx, storage)
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(client))

		assertCleanupReturns(t, b)
	})

	t.Run("BadConfig", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			PrvKey: "not a private key",
		})
		assert.NilError(t, err)
		assert.Assert(t, entry != nil)
		assert.NilError(t, storage.Put(ctx, entry))

		client, _, err := b.Client(ctx, storage)
		assert.ErrorContains(t, err, errClientCreate.Error())
		assert.Assert(t, is.Nil(client))

		assertCleanupReturns(t, b)
	})
}

func assertCleanupReturns(t *testing.T, b *backend) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		b.Cleanup(context.Background())
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Cleanup; callLock may have leaked")
	}
}

type hookStorage struct {
	logical.Storage
	onGet func(ctx context.Context, key string)
}

func (h *hookStorage) Get(ctx context.Context, key string) (*logical.StorageEntry, error) {
	entry, err := h.Storage.Get(ctx, key)
	if err == nil && h.onGet != nil {
		h.onGet(ctx, key)
	}

	return entry, err
}

type emptyConstraintCase struct {
	name   string
	key    string
	value  any
	expErr string
}

func emptyConstraintCases() []emptyConstraintCase {
	return []emptyConstraintCase{
		{
			name:   "RepositoriesEmptySlice",
			key:    keyRepos,
			value:  []any{},
			expErr: keyRepos + " cannot be empty",
		},
		{
			name:   "RepositoriesEmptyMap",
			key:    keyRepos,
			value:  map[string]any{},
			expErr: keyRepos + " cannot be empty",
		},
		{
			name:   "RepositoriesEmptyString",
			key:    keyRepos,
			value:  "",
			expErr: keyRepos + " cannot be empty",
		},
		{
			name:   "RepositoriesNil",
			key:    keyRepos,
			value:  nil,
			expErr: keyRepos + " cannot be empty",
		},
		{
			name:   "RepositoryIDsEmptySlice",
			key:    keyRepoIDs,
			value:  []any{},
			expErr: keyRepoIDs + " cannot be empty",
		},
		{
			name:   "RepositoryIDsEmptyMap",
			key:    keyRepoIDs,
			value:  map[string]any{},
			expErr: keyRepoIDs + " cannot be empty",
		},
		{
			name:   "RepositoryIDsEmptyString",
			key:    keyRepoIDs,
			value:  "",
			expErr: keyRepoIDs + " cannot be empty",
		},
		{
			name:   "RepositoryIDsNil",
			key:    keyRepoIDs,
			value:  nil,
			expErr: keyRepoIDs + " cannot be empty",
		},
		{
			name:   "PermissionsEmptySlice",
			key:    keyPerms,
			value:  []any{},
			expErr: keyPerms + " cannot be empty",
		},
		{
			name:   "PermissionsEmptyMap",
			key:    keyPerms,
			value:  map[string]any{},
			expErr: keyPerms + " cannot be empty",
		},
		{
			name:   "PermissionsEmptyString",
			key:    keyPerms,
			value:  "",
			expErr: "Field validation failed",
		},
		{
			name:   "PermissionsNil",
			key:    keyPerms,
			value:  nil,
			expErr: keyPerms + " cannot be empty",
		},
	}
}

type closeIdlerRoundTripper struct {
	closed atomic.Int64
}

func (r *closeIdlerRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, context.Canceled
}

func (r *closeIdlerRoundTripper) CloseIdleConnections() {
	r.closed.Add(1)
}

type connTrackingServer struct {
	*httptest.Server

	mu     sync.Mutex
	idle   map[net.Conn]struct{}
	closed map[net.Conn]struct{}
	notify chan struct{}
}

func newConnTrackingServer(t *testing.T) *connTrackingServer {
	t.Helper()

	s := &connTrackingServer{
		idle:   make(map[net.Conn]struct{}),
		closed: make(map[net.Conn]struct{}),
		notify: make(chan struct{}, 1),
	}

	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/"+testPath:
			w.Header().Set("Content-Type", "application/json")

			body, err := json.Marshal(map[string]any{
				"token":      testToken,
				"expires_at": testTokenExp,
			})
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)

				return
			}

			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write(body)
		case r.Method == http.MethodDelete && r.URL.Path == "/installation/token":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	ts.Config.ConnState = func(c net.Conn, state http.ConnState) {
		s.mu.Lock()

		switch state {
		case http.StateIdle:
			s.idle[c] = struct{}{}
		case http.StateClosed:
			s.closed[c] = struct{}{}
		}

		s.mu.Unlock()

		select {
		case s.notify <- struct{}{}:
		default:
		}
	}
	ts.StartTLS()

	s.Server = ts
	t.Cleanup(ts.Close)

	return s
}

func (s *connTrackingServer) waitForIdle(t *testing.T, want int) {
	t.Helper()

	s.waitForCount(t, "idle", want, func() int {
		return len(s.idle)
	})
}

func (s *connTrackingServer) waitForClosed(t *testing.T, want int) {
	t.Helper()

	s.waitForCount(t, "closed", want, func() int {
		return len(s.closed)
	})
}

func (s *connTrackingServer) waitForCount(t *testing.T, label string, want int, countFn func() int) {
	t.Helper()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()

	for {
		s.mu.Lock()
		got := countFn()
		s.mu.Unlock()

		if got >= want {
			return
		}

		select {
		case <-s.notify:
		case <-timer.C:
			t.Fatalf("timed out waiting for %d %s connections (got %d)", want, label, got)
		}
	}
}

func TestBackend_CleanAndInvalidate_CloseIdleConnections(t *testing.T) {
	t.Parallel()

	t.Run("CleanRegisteredAndIdempotentOnNilClient", func(t *testing.T) {
		t.Parallel()

		b, _ := testBackend(t)
		assert.Assert(t, b.Clean != nil)

		b.Cleanup(context.Background())

		b.clientLock.Lock()
		client := b.client
		b.clientLock.Unlock()

		assert.Assert(t, is.Nil(client))
	})

	cases := []struct {
		name string
		act  func(ctx context.Context, b *backend)
	}{
		{
			name: "Clean",
			act: func(ctx context.Context, b *backend) {
				b.Cleanup(ctx)
			},
		},
		{
			name: "Invalidate",
			act: func(ctx context.Context, b *backend) {
				b.Invalidate(ctx, pathPatternConfig)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"ClosesRealIdleConnections", func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			ts := newConnTrackingServer(t)
			b, storage := testBackend(t)

			assert.Assert(t, b.Clean != nil)

			entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: ts.URL,
			})
			assert.NilError(t, err)
			assert.NilError(t, storage.Put(ctx, entry))

			client, closer, err := b.Client(ctx, storage)
			assert.NilError(t, err)
			trustTestServer(t, client, ts.Server)

			_, err = client.Token(ctx, &tokenRequest{InstallationID: testInsID1})
			assert.NilError(t, err)

			_, err = client.RevokeToken(ctx, testToken)
			assert.NilError(t, err)

			closer()

			ts.waitForIdle(t, 2)

			ts.mu.Lock()
			closedBefore := len(ts.closed)
			ts.mu.Unlock()
			assert.Equal(t, closedBefore, 0)

			tc.act(ctx, b)

			b.clientLock.Lock()
			replaced := b.client
			b.clientLock.Unlock()
			assert.Assert(t, is.Nil(replaced))

			ts.waitForClosed(t, 2)
		})

		t.Run(tc.name+"ClosesCustomRoundTrippers", func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			b, storage := testBackend(t)

			assert.Assert(t, b.Clean != nil)

			entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			})
			assert.NilError(t, err)
			assert.NilError(t, storage.Put(ctx, entry))

			client, closer, err := b.Client(ctx, storage)
			assert.NilError(t, err)

			installRT := &closeIdlerRoundTripper{}
			revokeRT := &closeIdlerRoundTripper{}
			client.installationsClient.Transport = installRT
			client.revocationClient.Transport = revokeRT
			closer()

			tc.act(ctx, b)

			assert.Equal(t, installRT.closed.Load(), int64(1))
			assert.Equal(t, revokeRT.closed.Load(), int64(1))

			b.clientLock.Lock()
			replaced := b.client
			b.clientLock.Unlock()
			assert.Assert(t, is.Nil(replaced))
		})
	}

	t.Run("InvalidateNonConfigKeyKeepsClientAndConnections", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: testBaseURLValid,
		})
		assert.NilError(t, err)
		assert.NilError(t, storage.Put(ctx, entry))

		client, closer, err := b.Client(ctx, storage)
		assert.NilError(t, err)

		installRT := &closeIdlerRoundTripper{}
		revokeRT := &closeIdlerRoundTripper{}
		client.installationsClient.Transport = installRT
		client.revocationClient.Transport = revokeRT
		closer()

		b.Invalidate(ctx, "other")

		assert.Equal(t, installRT.closed.Load(), int64(0))
		assert.Equal(t, revokeRT.closed.Load(), int64(0))

		b.clientLock.Lock()
		retained := b.client
		b.clientLock.Unlock()
		assert.Assert(t, retained != nil)
		assert.Equal(t, retained.client, client)
	})

	t.Run("InvalidateClosesRetiredClientAfterLastCallerFinishes", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		ts := newConnTrackingServer(t)
		b, storage := testBackend(t)

		entry, err := logical.StorageEntryJSON(pathPatternConfig, &Config{
			AppID:   testAppID1,
			PrvKey:  testPrvKeyValid,
			BaseURL: ts.URL,
		})
		assert.NilError(t, err)
		assert.NilError(t, storage.Put(ctx, entry))

		client1, closer1, err := b.Client(ctx, storage)
		assert.NilError(t, err)
		trustTestServer(t, client1, ts.Server)

		client2, closer2, err := b.Client(ctx, storage)
		assert.NilError(t, err)
		assert.Equal(t, client1, client2)

		// Invalidate must return without waiting for in-flight callers.
		invDone := make(chan struct{})
		go func() {
			b.Invalidate(ctx, pathPatternConfig)
			close(invDone)
		}()

		select {
		case <-invDone:
		case <-time.After(2 * time.Second):
			closer1()
			closer2()
			t.Fatal("timed out waiting for Invalidate while callers held retired client")
		}

		b.clientLock.Lock()
		cached := b.client
		b.clientLock.Unlock()
		assert.Assert(t, is.Nil(cached))

		// Subsequent request after Invalidate reactivates a pooled connection on
		// the retired client.
		_, err = client1.Token(ctx, &tokenRequest{InstallationID: testInsID1})
		assert.NilError(t, err)

		ts.waitForIdle(t, 1)

		ts.mu.Lock()
		closedBeforeFirstRelease := len(ts.closed)
		ts.mu.Unlock()
		assert.Equal(t, closedBeforeFirstRelease, 0)

		// Releasing the first caller leaves one caller active; the retired
		// client still works and its idle connection is not closed yet.
		closer1()

		_, err = client2.Token(ctx, &tokenRequest{InstallationID: testInsID1})
		assert.NilError(t, err)

		ts.waitForIdle(t, 1)

		ts.mu.Lock()
		closedBeforeLastRelease := len(ts.closed)
		ts.mu.Unlock()
		assert.Equal(t, closedBeforeLastRelease, 0)

		// Releasing the last caller closes the retired client's idle connections
		// immediately instead of waiting for IdleConnTimeout.
		closer2()

		ts.waitForClosed(t, 1)
	})
}

func TestBackend_ConfigWriteDoesNotStallOnInFlightRequest(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	b, storage := testBackend(t)
	b.allowInsecureHTTP = true

	var (
		installationsStarted = make(chan struct{})
		releaseInstallations = make(chan struct{})
		startedOnce          sync.Once
		releaseOnce          sync.Once
		oldServerMintHits    atomic.Int64
		newServerMintHits    atomic.Int64
	)

	release := func() {
		releaseOnce.Do(func() {
			close(releaseInstallations)
		})
	}

	oldServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/app/installations":
			startedOnce.Do(func() {
				close(installationsStarted)
			})

			select {
			case <-releaseInstallations:
			case <-r.Context().Done():
				return
			}

			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(installationsJSON))
		case r.Method == http.MethodPost && r.URL.Path == "/"+testPath:
			oldServerMintHits.Add(1)
			http.Error(w, "token mint used stale config", http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer oldServer.Close()

	newServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/"+testPath {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		newServerMintHits.Add(1)

		body, err := json.Marshal(map[string]any{
			"token":      testToken,
			"expires_at": testTokenExp,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	}))
	defer newServer.Close()

	_, err := b.HandleRequest(ctx, &logical.Request{
		Storage:   storage,
		Operation: logical.CreateOperation,
		Path:      pathPatternConfig,
		Data: map[string]any{
			keyAppID:   testAppID1,
			keyPrvKey:  testPrvKeyValid,
			keyBaseURL: oldServer.URL,
		},
	})
	assert.NilError(t, err)

	type requestResult struct {
		resp *logical.Response
		err  error
	}

	var (
		instRes           requestResult
		installationsDone = make(chan struct{})
	)

	go func() {
		defer close(installationsDone)

		resp, reqErr := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.ReadOperation,
			Path:      pathPatternInstallations,
		})
		instRes = requestResult{resp: resp, err: reqErr}
	}()

	defer func() {
		release()
		<-installationsDone
	}()

	select {
	case <-installationsStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for installations request to reach upstream server")
	}

	var (
		cfgRes          requestResult
		configWriteDone = make(chan struct{})
	)

	go func() {
		defer close(configWriteDone)

		resp, reqErr := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.UpdateOperation,
			Path:      pathPatternConfig,
			Data: map[string]any{
				keyAppID:   testAppID2,
				keyPrvKey:  testPrvKeyValid,
				keyBaseURL: newServer.URL,
			},
		})
		cfgRes = requestResult{resp: resp, err: reqErr}
	}()

	defer func() {
		release()
		<-configWriteDone
	}()

	select {
	case <-configWriteDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for config write while installations request is in flight")
	}

	assert.NilError(t, cfgRes.err)
	assert.Assert(t, cfgRes.resp == nil || !cfgRes.resp.IsError())

	var (
		mintRes  requestResult
		mintDone = make(chan struct{})
	)

	go func() {
		defer close(mintDone)

		resp, reqErr := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.UpdateOperation,
			Path:      pathPatternToken,
			Data: map[string]any{
				keyInstallationID: testInsID1,
			},
		})
		mintRes = requestResult{resp: resp, err: reqErr}
	}()

	defer func() {
		release()
		<-mintDone
	}()

	select {
	case <-mintDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for token mint after config write while installations request is in flight")
	}

	assert.NilError(t, mintRes.err)
	assert.Assert(t, mintRes.resp != nil)
	assert.Assert(t, !mintRes.resp.IsError())
	assert.Equal(t, mintRes.resp.Data["token"], testToken)
	assert.Equal(t, newServerMintHits.Load(), int64(1))
	assert.Equal(t, oldServerMintHits.Load(), int64(0))

	release()

	select {
	case <-installationsDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for released installations request to complete")
	}

	assert.NilError(t, instRes.err)
	assert.Assert(t, instRes.resp != nil)
	assert.Assert(t, !instRes.resp.IsError())
	assert.Equal(t, instRes.resp.Data["octocat"], 1)
}

func TestBackend_CleanupWaitsForInFlightMint(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	b, storage := testBackend(t)
	b.allowInsecureHTTP = true

	var (
		mintStarted = make(chan struct{})
		releaseMint = make(chan struct{})
		startedOnce sync.Once
		releaseOnce sync.Once
	)

	release := func() {
		releaseOnce.Do(func() {
			close(releaseMint)
		})
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/"+testPath {
			w.WriteHeader(http.StatusNotFound)

			return
		}

		startedOnce.Do(func() {
			close(mintStarted)
		})

		select {
		case <-releaseMint:
		case <-r.Context().Done():
			return
		}

		body, err := json.Marshal(map[string]any{
			"token":      testToken,
			"expires_at": testTokenExp,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	}))
	defer ts.Close()

	_, err := b.HandleRequest(ctx, &logical.Request{
		Storage:   storage,
		Operation: logical.CreateOperation,
		Path:      pathPatternConfig,
		Data: map[string]any{
			keyAppID:   testAppID1,
			keyPrvKey:  testPrvKeyValid,
			keyBaseURL: ts.URL,
		},
	})
	assert.NilError(t, err)

	type requestResult struct {
		resp *logical.Response
		err  error
	}

	var (
		mintRes  requestResult
		mintDone = make(chan struct{})
	)

	go func() {
		defer close(mintDone)

		resp, reqErr := b.HandleRequest(ctx, &logical.Request{
			Storage:   storage,
			Operation: logical.UpdateOperation,
			Path:      pathPatternToken,
			Data: map[string]any{
				keyInstallationID: testInsID1,
			},
		})
		mintRes = requestResult{resp: resp, err: reqErr}
	}()

	defer func() {
		release()
		<-mintDone
	}()

	select {
	case <-mintStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for token mint to reach upstream server")
	}

	cleanupDone := make(chan struct{})

	go func() {
		b.Cleanup(ctx)
		close(cleanupDone)
	}()

	defer func() {
		release()
		<-cleanupDone
	}()

	select {
	case <-cleanupDone:
		t.Fatal("Cleanup returned while token mint was still in flight")
	case <-time.After(100 * time.Millisecond):
	}

	release()

	select {
	case <-mintDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for released token mint to complete")
	}

	assert.NilError(t, mintRes.err)
	assert.Assert(t, mintRes.resp != nil)
	assert.Assert(t, !mintRes.resp.IsError())
	assert.Equal(t, mintRes.resp.Data["token"], testToken)

	select {
	case <-cleanupDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Cleanup after token mint completed")
	}

	b.clientLock.Lock()
	client := b.client
	b.clientLock.Unlock()
	assert.Assert(t, is.Nil(client))
}
