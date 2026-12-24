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
GitHub Apps Token Backend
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

type backend struct {
	*framework.Backend

	// allowInsecureHTTP is a process-level development override captured when
	// the backend starts; it cannot be changed through an OpenBao request.
	allowInsecureHTTP bool

	// The cached GitHub client and the lock protecting pointer reads,
	// creation and invalidation when configuration changes.
	client     *Client
	clientLock sync.RWMutex

	// callLock tracks GitHub API calls in flight. Client acquires a read lock
	// and hands its release to the caller; clean acquires the write lock so
	// plugin unload waits for active calls to finish.
	//
	// Lock order: callLock before clientLock.
	callLock sync.RWMutex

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
	defer b.clientLock.Unlock()

	if b.client != nil {
		b.client.CloseIdleConnections()
		b.client = nil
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

	b.clientLock.RLock()
	client := b.client
	b.clientLock.RUnlock()

	if client == nil {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}

		var err error
		if client, err = b.createClient(ctx, s); err != nil {
			return nil, nil, err
		}
	}

	handedOff = true

	var once sync.Once

	return client, func() { once.Do(b.callLock.RUnlock) }, nil
}

// createClient creates and caches a client from the stored configuration if
// there is none.
func (b *backend) createClient(ctx context.Context, s logical.Storage) (*Client, error) {
	// Hold the write lock across the config read and client publish so a
	// concurrent resetClient cannot be lost behind a stale creation.
	b.clientLock.Lock()
	defer b.clientLock.Unlock()

	if b.client != nil {
		return b.client, nil
	}

	config, err := b.Config(ctx, s)
	if err != nil {
		return nil, err
	}

	client, err := newClient(config, b.allowInsecureHTTP)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errClientCreate, err)
	}

	b.client = client

	b.Logger().Debug("created GitHub App installation client",
		"base_url", config.BaseURL,
		"app_id", strconv.Itoa(config.AppID),
	)

	return client, nil
}
