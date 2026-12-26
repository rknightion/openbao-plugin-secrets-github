package github

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
)

// Linker-provided project/build information.
var projectVersion string

const backendHelp = `
Mint short-lived GitHub App installation tokens.

Write the GitHub App settings to config, then read installations to find its
installation IDs. Store a reusable token scope at permissionset/<name> and list
stored sets with permissionsets.

Use token/<permissionset> to mint a token with a stored scope, or token to
supply the installation and scope in the request. Read info for plugin details
and metrics for operational metrics. All paths are relative to the mount.
`

const (
	backendSecretType = "github_token"
	keyRevocationURL  = "revocation_url"
)

const (
	errBackendConfigNil = Error("backend configuration was nil")
	errConfRetrieval    = Error("failed to get configuration from storage")
	errConfUnmarshal    = Error("failed to unmarshal configuration from JSON")
	errClientCreate     = Error("failed to create an authenticated GitHub client")
)

type clientEntry struct {
	client  *Client
	refs    int
	retired bool
}

type backend struct {
	*framework.Backend

	// allowInsecureHTTP is a process-level development override captured when
	// the backend starts; it cannot be changed through an OpenBao request.
	allowInsecureHTTP bool

	// The cached GitHub client entry and the lock protecting pointer reads,
	// creation, reference counts and invalidation when configuration changes.
	client     *clientEntry
	clientLock sync.Mutex

	// callLock tracks GitHub API calls in flight. Client acquires a read lock
	// and hands its release to the caller; clean acquires the write lock so
	// plugin unload waits for active calls to finish.
	//
	// Lock order: callLock before clientLock; configLock before clientLock.
	// callLock and configLock are never held together.
	callLock sync.RWMutex

	// configLock serialises config writes and deletes from the initial storage
	// read through storage persistence/deletion and client invalidation so
	// concurrent partial updates cannot overwrite each other.
	configLock sync.Mutex

	// Shared transport for lease revocation so connections are reused across
	// revocations while keeping URLs and redirect checks lease-bound.
	revocationTransport *http.Transport

	permissionsetLock sync.Mutex
}

// Factory creates a configured logical.Backend for the GitHub plugin.
func Factory(ctx context.Context, conf *logical.BackendConfig) (logical.Backend, error) {
	b := &backend{
		allowInsecureHTTP:   insecureHTTPAllowed(),
		revocationTransport: newHTTPTransport(),
	}

	b.Backend = &framework.Backend{
		Help:        strings.TrimSpace(backendHelp),
		BackendType: logical.TypeLogical,
		PathsSpecial: &logical.Paths{
			Unauthenticated: []string{pathPatternInfo, pathPatternMetrics},
			SealWrapStorage: []string{pathPatternConfig},
		},
		Paths: []*framework.Path{
			b.pathInfo(),
			b.pathInstallations(),
			b.pathMetrics(),
			b.pathConfig(),
			b.pathToken(),
			b.pathTokenPermissionSet(),
			b.pathPermissionSet(),
			b.pathPermissionSetList(),
		},
		Secrets: []*framework.Secret{{
			Type: backendSecretType,
			Fields: map[string]*framework.FieldSchema{
				"token": {
					Type:        framework.TypeString,
					Description: "GitHub token.",
				},
				keyRevocationURL: {
					Type:        framework.TypeString,
					Description: "Immutable GitHub token revocation URL.",
				},
			},
			// Allow explicit GitHub token revocation via the Vault lease API.
			Revoke: b.Revoke,
			// NOTE: Unfortunately GitHub has no mechanism for renewing tokens.
			// Renew:
		}},
		Clean:          b.clean,
		Invalidate:     b.Invalidate,
		RunningVersion: projectVersion,
	}

	if conf == nil {
		return nil, errBackendConfigNil
	}

	if err := b.Setup(ctx, conf); err != nil {
		// NOTE: Setup never errors in current Hashicorp SDK.
		return nil, err
	}

	b.Logger().Info("plugin backend successfully initialised")

	return b, nil
}

// clean releases backend resources when the plugin is unloaded.
func (b *backend) clean(_ context.Context) {
	b.callLock.Lock()
	defer b.callLock.Unlock()

	b.resetClient()

	if b.revocationTransport != nil {
		b.revocationTransport.CloseIdleConnections()
	}
}

// Invalidate resets the plugin. It is called when a key is updated via
// replication.
func (b *backend) Invalidate(_ context.Context, key string) {
	if key == pathPatternConfig {
		// Configuration has changed so reset the client.
		b.resetClient()
	}
}

func (b *backend) resetClient() {
	b.clientLock.Lock()
	entry := b.client
	if entry != nil {
		entry.retired = true
		b.client = nil
	}
	b.clientLock.Unlock()

	if entry != nil {
		entry.client.CloseIdleConnections()
	}
}

// Config parses and returns the configuration data from the storage backend. An
// empty config is returned in the case where there is no existing in storage.
func (b *backend) Config(ctx context.Context, s logical.Storage) (*Config, error) {
	c := NewConfig()

	entry, err := s.Get(ctx, pathPatternConfig)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errConfRetrieval, err)
	}

	if entry == nil || len(entry.Value) == 0 {
		return c, nil
	}

	if err = entry.DecodeJSON(&c); err != nil {
		return nil, fmt.Errorf("%w: %w", errConfUnmarshal, err)
	}

	return c, nil
}

// Client returns a client for interfacing the configured GitHub App. Resets due
// to configuration updates are safely handled. Users are expected to use the
// returned closer when finished.
func (b *backend) Client(ctx context.Context, s logical.Storage) (*Client, func(), error) {
	b.callLock.RLock()

	handedOff := false
	defer func() {
		if !handedOff {
			b.callLock.RUnlock()
		}
	}()

	b.clientLock.Lock()
	entry := b.client
	if entry != nil {
		entry.refs++
	}
	b.clientLock.Unlock()

	if entry == nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}

		var err error
		if entry, err = b.createClient(ctx, s); err != nil {
			return nil, nil, err
		}
	}

	handedOff = true

	var once sync.Once

	return entry.client, func() {
		once.Do(func() {
			b.releaseClient(entry)
		})
	}, nil
}

func (b *backend) releaseClient(entry *clientEntry) {
	defer b.callLock.RUnlock()

	b.clientLock.Lock()
	entry.refs--
	closeRetired := entry.retired && entry.refs == 0
	b.clientLock.Unlock()

	if closeRetired {
		entry.client.CloseIdleConnections()
	}
}

// createClient creates and caches a client from the stored configuration if
// there is none, returning the entry with one active reference already held for
// the caller.
func (b *backend) createClient(ctx context.Context, s logical.Storage) (*clientEntry, error) {
	// Hold clientLock across the config read and client publish so a
	// concurrent resetClient cannot be lost behind a stale creation.
	b.clientLock.Lock()
	defer b.clientLock.Unlock()

	if b.client != nil {
		b.client.refs++

		return b.client, nil
	}

	config, err := b.Config(ctx, s)
	if err != nil {
		return nil, err
	}

	if err := validateConfigured(config); err != nil {
		return nil, err
	}

	client, err := newClient(config, b.allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errClientCreate, err)
	}

	entry := &clientEntry{
		client: client,
		refs:   1,
	}
	b.client = entry

	b.Logger().Debug("created GitHub App installation client",
		"base_url", config.BaseURL,
		"app_id", strconv.Itoa(config.AppID),
	)

	return entry, nil
}

func validateConfigured(config *Config) error {
	var missing []string
	if config.AppID <= 0 {
		missing = append(missing, keyAppID)
	}

	if strings.TrimSpace(config.PrvKey) == "" {
		missing = append(missing, keyPrvKey)
	}

	if len(missing) == 0 {
		return nil
	}

	// Return logical.CodedError unwrapped: the OpenBao SDK plugin RPC layer
	// detects logical.HTTPCodedError via a direct type switch, so wrapping
	// would turn this back into HTTP 500 over plugin IPC.
	return logical.CodedError(
		http.StatusBadRequest,
		fmt.Sprintf("%s: github/config is not configured (missing %s)", errClientCreate, strings.Join(missing, ", ")),
	)
}
