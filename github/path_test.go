package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openbao/openbao/sdk/v2/framework"
	"github.com/openbao/openbao/sdk/v2/logical"
	"gotest.tools/v3/assert"

	is "gotest.tools/v3/assert/cmp"
)

// testFieldValidation is a helper that verifies the operation on the given path
// has field validation.
func testFieldValidation(t *testing.T, o logical.Operation, p string) {
	t.Helper()

	b, storage := testBackend(t)
	_, err := b.HandleRequest(context.Background(), &logical.Request{
		Storage:   storage,
		Operation: o,
		Path:      p,
		Data: map[string]any{
			"nonexistent": true,
		},
	})

	assert.ErrorContains(t, err, "unknown field")
}

func TestBackend_PermissionsInput(t *testing.T) {
	t.Parallel()

	const setPath = "permissionset/example"
	want := map[string]string{"contents": "read", "pull_requests": "write"}
	cases := []struct {
		name    string
		input   any
		invalid bool
	}{
		{name: "CommaSeparated", input: "contents=read,pull_requests=write"},
		{name: "RepeatedArguments", input: []any{"contents=read", "pull_requests=write"}},
		{name: "JSONMap", input: map[string]any{"contents": "read", "pull_requests": "write"}},
		{name: "MalformedRemainder", input: "contents=read,pull_requests", invalid: true},
		{name: "TrailingComma", input: "contents=read,", invalid: true},
		{name: "DuplicateExpandedKey", input: []any{"contents=read,pull_requests=read", "pull_requests=write"}, invalid: true},
		{name: "JSONMapNotAList", input: map[string]any{"contents": "read,pull_requests=write"}, invalid: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			b, storage := testBackend(t)
			request := func(op logical.Operation, path string, data map[string]any) *logical.Response {
				t.Helper()
				resp, err := b.HandleRequest(t.Context(), &logical.Request{
					Storage:   storage,
					Operation: op,
					Path:      path,
					Data:      data,
				})
				assert.NilError(t, err)
				return resp
			}
			input := map[string]any{keyInstallationID: 1, keyPerms: tc.input}

			if tc.invalid {
				// There is no client configured: parsing must reject the request first.
				assertRejected := func(path string) {
					t.Helper()
					resp := request(logical.CreateOperation, path, input)
					if assert.Check(t, resp != nil && resp.IsError(), "%s must reject malformed permissions", path) {
						assert.Check(t, is.ErrorContains(resp.Error(), "key=value pairs"), path)
					}
				}
				assertRejected(setPath)
				assert.Check(t, is.Nil(request(logical.ReadOperation, setPath, nil)), "invalid permission set must not be stored")
				assertRejected(pathPatternToken)
				return
			}

			assert.Assert(t, is.Nil(request(logical.CreateOperation, setPath, input)))
			stored := request(logical.ReadOperation, setPath, nil)
			assert.Assert(t, stored != nil)
			assert.Check(t, is.DeepEqual(stored.Data[keyPerms], want), "stored permissions")

			ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					Permissions map[string]string `json:"permissions"`
				}
				assert.Check(t, json.NewDecoder(r.Body).Decode(&body))
				assert.Check(t, is.DeepEqual(body.Permissions, want), "GitHub request permissions")
				w.WriteHeader(http.StatusCreated)
				assert.Check(t, json.NewEncoder(w).Encode(map[string]string{
					"token":      "synthetic-token",
					"expires_at": testTokenExp,
				}))
			}))
			defer ts.Close()

			assert.Assert(t, is.Nil(request(logical.CreateOperation, pathPatternConfig, map[string]any{
				keyAppID:   1,
				keyPrvKey:  generateTestRSAPrvKey(t),
				keyBaseURL: ts.URL,
			})))
			trustBackendTestServer(t, b, storage, ts)

			for _, resp := range []*logical.Response{
				request(logical.CreateOperation, pathPatternToken, input),
				request(logical.ReadOperation, pathPatternToken+"/example", nil),
			} {
				assert.Assert(t, resp != nil)
				assert.Equal(t, resp.Data["token"], "synthetic-token")
			}
		})
	}
}

func TestPathValidateFields(t *testing.T) {
	t.Parallel()

	testFieldData := &framework.FieldData{
		Schema: map[string]*framework.FieldSchema{
			"testInt":    {Type: framework.TypeInt},
			"testString": {Type: framework.TypeString},
			"testMap":    {Type: framework.TypeMap},
		},
	}

	cases := []struct {
		name string
		data map[string]any
		err  error
	}{
		{
			name: "HappyPath",
			data: map[string]any{
				"testInt":    1985,
				"testString": "Scotland",
			},
		},
		{
			name: "Empty",
			data: map[string]any{},
		},
		{
			name: "UnknownField",
			data: map[string]any{
				"unknownField": 1989,
			},
			err: errUnknownField,
		},
		{
			name: "UnknownFields",
			data: map[string]any{
				"testInt":       1985,
				"testString":    "Scotland",
				"unknownField1": "",
				"unknownField2": 0.09,
			},
			err: errUnknownFields,
		},
	}

	for _, tc := range cases {

		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := validateFields(&logical.Request{Data: tc.data}, testFieldData)

			if tc.err != nil {
				assert.ErrorContains(t, err, tc.err.Error())
			} else {
				assert.NilError(t, err)
			}
		})
	}
}
