package github

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/assert"

	"github.com/hashicorp/go-hclog"
	is "gotest.tools/assert/cmp"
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

	return b.(*backend), config.StorageView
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
			name: "Organization",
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
				triggered   atomic.Bool
				invalidated atomic.Bool
				invDone     = make(chan struct{})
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
						invalidated.Store(true)
					}()
				},
			}

			client, closer, err := b.Client(ctx, wrapped)
			assert.NilError(t, err)
			assert.Assert(t, client != nil)
			assert.Assert(t, closer != nil)

			inv := invalidated.Load()
			appID := client.AppID

			closer()
			<-invDone

			// While the caller held the read lock, if Invalidate had already
			// completed, Client must not have returned the invalidated client.
			if inv {
				assert.Equal(t, appID, testAppID2)
			}
		}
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
	})

	t.Run("FailedStorage", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()

		b, storage := testBackend(t, failVerbRead)

		client, _, err := b.Client(ctx, storage)
		assert.ErrorContains(t, err, errConfRetrieval.Error())
		assert.Assert(t, is.Nil(client))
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
	})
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
