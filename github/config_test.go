package github

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"github.com/openbao/openbao/sdk/v2/framework"

	"gotest.tools/v3/assert"
)

const (
	testAppID1      = 45793
	testAppID2      = 45794
	testInsID1      = 5018415
	testInsID2      = 5018416
	testOrgName1    = "test-1"
	testOrgName2    = "test-2"
	testPrvKeyValid = `-----BEGIN RSA PRIVATE KEY-----
MIIEpAIBAAKCAQEAvPdtXHe2CjNgCZbjpPGT9tkOloOvEfrqQhW5uGq2vRepdMWE
rrV0CtcIk6kYRPfW9D8+XZfI7YBnW2uy/CqTUVWqVfnz70uOzurmOAeYOVzwQtHB
e4GXrdVZR2pKD1De2hO5o1QL09Er99EMxaD9mPFsWqj0ybrYYRPeT0b0kgmdwgu7
QRJjUW6Ynbb6GCYI3VcRkxaEE3Hd9BQhDyLpXAnyStM1h5hnxDsx5hGnbadWyII0
ztLQjFlNDkv/5gvaPTgyq7VI5lKy5nCoIuAhKfAMim6Wv6XkLO0eamXDSzleCAkV
A4X14fwFB1lTh07h/rITsqnLlzmSivov243lXwIDAQABAoIBAAIsjpOLxQplAOvb
Uo8pQFyMrsBIj5ETY/KSsWpPv/548TgotZgU+lrNkomwXlkcyNpSh/MnteYVnhrN
KGgCTWOYKreGgqn0IpZ62V83pyaxzQnXw/QZz5buZ3KM5IE8mvPDWlVouCIdu/XD
7/OuIHzL+kUowHg5sBed1ObwmAu+D4ASld+Hey0cz4Vo2am3jIYigSju/9P5rpg0
m0tzIzDHkTRVS2j/2mxROPSDMtx79bH7XyqP7bWwP5ohAIHLuBCmNDotAlrwS5/S
5uHwuUHapK5UnhSk0E1Ljzj6Uj1Y16OxodsW0wWvckiFZyVCTqzVWDUfAGbY8Yy/
hv05BsECgYEA7+71Brxeoam3KY4qF9zGzFi6l0ovqXboXk7JZ/IgquYb8xrNC99h
K4wOts8eYYQInJGFv2nowjqqMh1R6ALKPudf0QLNvXiQjmP/hViXoYLLWhQZcTqh
f3XIFrFG4lKZaFfbbUTB8c4hqjyhaGALzZdIOecguc5Eekgd8rHT+FECgYEAyZ7F
6s2UR+eNHi37NDQrjBLcjCF2jYxoCCwDl9IqxPCUXkmoiqklGNnoJPDfHUcMq/mC
hQjfGVBXEfxQy5BWBn/azNHoCxtffWyIqaJabR9eO/pON2zyaso0ePD1Cy9CmHoa
HadyfiH0K0UNl2f1Awpgq3Y+iVkjIo0wh5pxRq8CgYEAlN5oC4jfEmFyMwdxWKL0
eh/nji1Ki1Qq8zDhSGx0FnV2DA2qAd7UtKdPDeBO0mSQz0x/dveoorKxnSySAGmS
wRrgWZfqvc/LqX2kMkF4u46iy75C1v1w7NvQjTvrZkunwZUZoZ+S0ox6WN0LrO5D
BIoEF2Ev7flshY6vfkEV6zECgYBDqojMHADW/Qxsg4waYiP3V+EzGov6R5Qmofb2
vi9id0ekOV5aYxgzNfbmZvzKi6ziDtRSJ78QdNk0DRVkrGViuwhI023oRGCQ7JsV
K4rjsrJiuMgFbAgT9RcVO/FRtqPIHrqjFy6izGxxFTTRiq89PP9irEWivQrArtgJ
urinuwKBgQCnXeqv8R4Rc3AVYK4PPGhkJHdO603HLwyWKjZaTT5voHUr19gQs9uW
WW+XkxRkmQ3GiAFzrwM/aI/86E2+ZNQNHvKQ+3MYh0/npuJgumszNWlmwWfxZV5o
VLzTE2sMc4ivGY2f9WcCvOIVXwYnKbDOTDJ0GicdWPljnRsZSNBxKQ==
-----END RSA PRIVATE KEY-----`
	testBaseURLValid          = githubPublicAPI
	testBaseURLOther          = "https://github.example.com/api/v3"
	testBaseURLInvalid        = "not a valid url"
	testErrBaseURLNeedsPrvKey = Error("prv_key must be provided when changing base_url")
)

func generateTestRSAPrvKey(t *testing.T) string {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NilError(t, err)

	return encodeTestPEM(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
}

func generateTestPKCS8Key(t *testing.T, key any) string {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(key)
	assert.NilError(t, err)

	return encodeTestPEM(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func encodeTestPEM(block *pem.Block) string {
	return strings.TrimSpace(string(pem.EncodeToMemory(block)))
}

type testPEMFixtures struct {
	rsaPublicKey       *rsa.PublicKey
	rsaPKCS8           string
	ecdsaPKCS8         string
	ed25519PKCS8       string
	ecdsaSEC1          string
	rsaPublicPEM       string
	corruptPKCS8       string
	corruptPKCS1       string
	encryptedPKCS8     string
	encryptedLegacyRSA string
}

func newTestPEMFixtures(t *testing.T) testPEMFixtures {
	t.Helper()

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	assert.NilError(t, err)
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	assert.NilError(t, err)
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	assert.NilError(t, err)

	ecSEC1DER, err := x509.MarshalECPrivateKey(ecKey)
	assert.NilError(t, err)
	pubDER, err := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	assert.NilError(t, err)

	return testPEMFixtures{
		rsaPublicKey:   &rsaKey.PublicKey,
		rsaPKCS8:       generateTestPKCS8Key(t, rsaKey),
		ecdsaPKCS8:     generateTestPKCS8Key(t, ecKey),
		ed25519PKCS8:   generateTestPKCS8Key(t, edKey),
		ecdsaSEC1:      encodeTestPEM(&pem.Block{Type: "EC PRIVATE KEY", Bytes: ecSEC1DER}),
		rsaPublicPEM:   encodeTestPEM(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}),
		corruptPKCS8:   encodeTestPEM(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("corrupt-pkcs8-key-bytes")}),
		corruptPKCS1:   encodeTestPEM(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte("corrupt-pkcs1-key-bytes")}),
		encryptedPKCS8: encodeTestPEM(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: []byte("encrypted-pkcs8-key-bytes")}),
		encryptedLegacyRSA: encodeTestPEM(&pem.Block{
			Type: "RSA PRIVATE KEY",
			Headers: map[string]string{
				"Proc-Type": "4,ENCRYPTED",
				"DEK-Info":  "AES-128-CBC,0123456789ABCDEF0123456789ABCDEF",
			},
			Bytes: []byte("encrypted-legacy-rsa-bytes"),
		}),
	}
}

func TestParseBaseURLAllowsExplicitDevelopmentHTTP(t *testing.T) {
	t.Parallel()

	const developmentURL = "http://localhost/api/v3"

	baseURL, err := parseBaseURL(developmentURL, true)
	assert.NilError(t, err)
	assert.Equal(t, baseURL.String(), developmentURL)
}

func TestParseBaseURLRejectsRemoteDevelopmentHTTP(t *testing.T) {
	t.Parallel()

	baseURL, err := parseBaseURL("http://github.example.com/api/v3", true)
	assert.ErrorContains(t, err, errInsecureBaseURLLocal.Error())
	assert.Assert(t, baseURL == nil)
}

func TestConfig_Update(t *testing.T) {
	t.Parallel()

	secondPrvKey := generateTestRSAPrvKey(t)
	keys := newTestPEMFixtures(t)

	cases := []struct {
		err     error
		new     *Config
		exp     *Config
		data    *framework.FieldData
		name    string
		changed bool
	}{
		{
			name: "Empty",
			new:  &Config{},
			exp:  &Config{},
			err:  errFieldDataNil,
		},
		{
			name: "Persists",
			new: &Config{
				AppID: testAppID1,
			},
			exp: &Config{
				AppID: testAppID1,
			},
			data:    &framework.FieldData{},
			changed: false,
		},
		{
			name: "Overwrites",
			new: &Config{
				AppID: testAppID1,
			},
			exp: &Config{
				AppID: testAppID2,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyAppID: testAppID2,
				},
			},
			changed: true,
		},
		{
			name: "OverwritesAndAdds",
			new: &Config{
				AppID: testAppID1,
			},
			exp: &Config{
				AppID:   testAppID2,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyAppID:   testAppID2,
					keyPrvKey:  testPrvKeyValid,
					keyBaseURL: testBaseURLValid,
				},
			},
			changed: true,
		},
		{
			name: "BaseURLInvalid",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLInvalid,
				},
			},
			changed: false,
			err:     errUnableToParseBaseURL,
		},
		{
			name: "BaseURLHTTP",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: "http://github.example.com/api/v3",
				},
			},
			changed: false,
			err:     errBaseURLMustUseHTTPS,
		},
		{
			name: "BaseURLHostless",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: "https:///api/v3",
				},
			},
			changed: false,
			err:     errBaseURLMissingHost,
		},
		{
			name: "BaseURLUserInfo",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: "https://example-user@github.example.com/api/v3",
				},
			},
			changed: false,
			err:     errBaseURLHasUserInfo,
		},
		{
			name: "AppIDZero",
			new: &Config{
				AppID: testAppID1,
			},
			exp: &Config{
				AppID: testAppID1,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyAppID: 0,
				},
			},
			changed: false,
			err:     errAppIDMustBePositive,
		},
		{
			name: "AppIDNegative",
			new: &Config{
				AppID: testAppID1,
			},
			exp: &Config{
				AppID: testAppID1,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyAppID: -5,
				},
			},
			changed: false,
			err:     errAppIDMustBePositive,
		},
		{
			name: "BaseURLCanonicalizesHTTPSScheme",
			new:  &Config{},
			exp: &Config{
				BaseURL: testBaseURLOther,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: "HTTPS://github.example.com/api/v3",
				},
			},
			changed: true,
		},
		{
			name: "BaseURLChangeWithoutPrvKey",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLOther,
				},
			},
			changed: false,
			err:     testErrBaseURLNeedsPrvKey,
		},
		{
			name: "BaseURLChangeToDefaultWithoutPrvKey",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLOther,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLOther,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLValid,
				},
			},
			changed: false,
			err:     testErrBaseURLNeedsPrvKey,
		},
		{
			name: "BaseURLChangeFromEmptyWithoutPrvKey",
			new: &Config{
				PrvKey: testPrvKeyValid,
			},
			exp: &Config{
				PrvKey: testPrvKeyValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLValid,
				},
			},
			changed: false,
			err:     testErrBaseURLNeedsPrvKey,
		},
		{
			name: "BaseURLChangeTrailingSlashWithoutPrvKey",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLValid + "/",
				},
			},
			changed: false,
			err:     testErrBaseURLNeedsPrvKey,
		},
		{
			name: "BaseURLClearWithoutPrvKey",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: "",
				},
			},
			changed: false,
			err:     errUnableToParseBaseURL,
		},
		{
			name: "BaseURLChangeWithInvalidPrvKeyLeavesConfigUnchanged",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLOther,
					keyPrvKey:  "definitely not a PEM encoded private key",
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "BaseURLChangeWithEmptyPrvKeyLeavesConfigUnchanged",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLOther,
					keyPrvKey:  "",
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "BaseURLChangeWithSamePrvKey",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLOther,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLOther,
					keyPrvKey:  testPrvKeyValid,
				},
			},
			changed: true,
		},
		{
			name: "BaseURLChangeWithNewPrvKey",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  secondPrvKey,
				BaseURL: testBaseURLOther,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLOther,
					keyPrvKey:  secondPrvKey,
				},
			},
			changed: true,
		},
		{
			name: "BaseURLChangeWithoutStoredPrvKey",
			new: &Config{
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				BaseURL: testBaseURLOther,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLOther,
				},
			},
			changed: true,
		},
		{
			name: "BaseURLUnchangedWithoutPrvKey",
			new: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLValid,
				},
			},
			changed: false,
		},
		{
			name: "BaseURLUnchangedWithOtherFieldUpdateWithoutPrvKey",
			new: &Config{
				AppID:   testAppID1,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			exp: &Config{
				AppID:   testAppID2,
				PrvKey:  testPrvKeyValid,
				BaseURL: testBaseURLValid,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyBaseURL: testBaseURLValid,
					keyAppID:   testAppID2,
				},
			},
			changed: true,
		},
		{
			name: "PrivateKeyNotPEMEncoded",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: "definitely not a PEM encoded private key",
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "PrivateKeyInvalid",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: strings.Replace(testPrvKeyValid, "5", "6", 1),
				},
			},
			changed: false,
			err:     errUnableToParsePrvKey,
		},
		{
			name: "PrivateKeyPKCS8RSAVerbatim",
			new:  &Config{},
			exp: &Config{
				PrvKey: keys.rsaPKCS8,
			},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.rsaPKCS8,
				},
			},
			changed: true,
		},
		{
			name: "PrivateKeyPKCS8ECDSARejected",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.ecdsaPKCS8,
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "PrivateKeyPKCS8Ed25519Rejected",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.ed25519PKCS8,
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "PrivateKeyPKCS8Corrupt",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.corruptPKCS8,
				},
			},
			changed: false,
			err:     errUnableToParsePrvKey,
		},
		{
			name: "PrivateKeyPKCS1TrailingGarbage",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: testPrvKeyValid + "\ntrailing-garbage",
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "PrivateKeyPKCS8TrailingGarbage",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.rsaPKCS8 + "\ntrailing-garbage",
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "PrivateKeyPublicPEMRejected",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.rsaPublicPEM,
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "PrivateKeyECPrivatePEMRejected",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.ecdsaSEC1,
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
		{
			name: "PrivateKeyEncryptedPKCS8Rejected",
			new:  &Config{},
			exp:  &Config{},
			data: &framework.FieldData{
				Raw: map[string]any{
					keyPrvKey: keys.encryptedPKCS8,
				},
			},
			changed: false,
			err:     errKeyNotPEMFormat,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if tc.data != nil {
				b := new(backend)
				tc.data.Schema = b.pathConfig().Fields
			}

			changed, err := tc.new.Update(tc.data)
			if tc.err != nil {
				assert.ErrorContains(t, err, tc.err.Error())
			} else {
				assert.NilError(t, err)
			}
			assert.Equal(t, changed, tc.changed)
			assert.DeepEqual(t, tc.new, tc.exp)
		})
	}
}
