package cloud

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func encrypt(t *testing.T, plain string) string {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	padding := aes.BlockSize - len(plain)%aes.BlockSize
	data := append([]byte(plain), bytes.Repeat([]byte{byte(padding)}, padding)...)
	cipher.NewCBCEncrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(data, data)
	return base64.StdEncoding.EncodeToString(data)
}

func TestLocalPassword(t *testing.T) {
	d := Device{LocalCredentials: encrypt(t, `{"serial":"X","apPasswordHash":"secret=="}`)}
	if password, err := d.LocalPassword(); err != nil || password != "secret==" {
		t.Fatalf("password = %q, %v", password, err)
	}
	for _, bad := range []string{"", "%%", "QUJD", encrypt(t, `{}`), encrypt(t, `nonsense`)} {
		if _, err := (Device{LocalCredentials: bad}).LocalPassword(); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestLoginFlow(t *testing.T) {
	status := "ACTIVE"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if r.Method == http.MethodPost {
			if err := json.UnmarshalRead(r.Body, &body); err != nil {
				t.Error(err)
			}
			if body["email"] != "me@example.com" || r.URL.Query().Get("country") != "DE" {
				t.Errorf("unexpected request %s %v", r.URL, body)
			}
		}
		switch r.URL.Path {
		case "/v1/provisioningservice/application/Android/version":
			_, _ = w.Write([]byte(`"5.0"`))
		case "/v3/userregistration/email/userstatus":
			_, _ = w.Write([]byte(`{"accountStatus":"` + status + `"}`))
		case "/v3/userregistration/email/auth":
			_, _ = w.Write([]byte(`{"challengeId":"c1"}`))
		case "/v3/userregistration/email/verify":
			if body["otpCode"] != "123456" || body["challengeId"] != "c1" || body["password"] != "pw" {
				http.Error(w, "echo pw", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"token":"t0","tokenType":"Bearer"}`))
		case "/v2/provisioningservice/manifest":
			if r.Header.Get("Authorization") != "Bearer t0" {
				http.Error(w, "", http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`[{"Serial":"S","Name":"Office","ProductType":"897","LocalCredentials":"x","Extra":1}]`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c := New("DE")
	c.BaseURL = server.URL

	challenge, err := c.RequestCode(t.Context(), "me@example.com")
	if err != nil || challenge != "c1" {
		t.Fatalf("challenge = %q, %v", challenge, err)
	}
	err = c.Login(t.Context(), "me@example.com", "pw", challenge, "000000")
	if !errors.Is(err, ErrRefused) || strings.Contains(err.Error(), "pw") {
		t.Fatalf("wrong code: %v", err)
	}
	if err := c.Login(t.Context(), "me@example.com", "pw", challenge, "123456"); err != nil {
		t.Fatal(err)
	}
	devices, err := c.Devices(t.Context())
	if err != nil || len(devices) != 1 || devices[0].Name != "Office" {
		t.Fatalf("devices = %v, %v", devices, err)
	}
	status = "UNREGISTERED"
	if _, err := c.RequestCode(t.Context(), "me@example.com"); !errors.Is(err, ErrAccount) {
		t.Fatalf("inactive account: %v", err)
	}
}

func TestRateLimitNamesStepAndTime(t *testing.T) {
	retryAfter, body := "84", "error code: 1015"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != userAgent {
			t.Errorf("User-Agent = %q", got)
		}
		w.Header().Set("Retry-After", retryAfter)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	c := New("DE")
	c.BaseURL = server.URL
	check := func(wait time.Duration, cloudflare bool) {
		t.Helper()
		err := c.Login(t.Context(), "me@example.com", "pw", "c1", "123456")
		limit, ok := errors.AsType[*RateLimitError](err)
		if !ok || limit.Cloudflare != cloudflare || limit.Step != verifyPath {
			t.Fatalf("err = %#v", err)
		}
		if left := time.Until(limit.Until); left < wait || left > wait+2*time.Minute {
			t.Fatalf("wait = %v, want about %v", left, wait)
		}
		if strings.Contains(err.Error(), "me@example.com") {
			t.Fatalf("message = %q", err)
		}
	}
	check(84*time.Second, true)
	retryAfter, body = "", `{"message":"slow down"}`
	check(verifyWait, false)
}

func TestUnusableAnswers(t *testing.T) {
	const (
		userStatus = "/v3/userregistration/email/userstatus"
		auth       = "/v3/userregistration/email/auth"
		email      = "me@example.com"
	)
	type answer struct {
		status int
		body   string
	}
	requestCode := func(c *Client) error { _, err := c.RequestCode(t.Context(), email); return err }
	login := func(c *Client) error { return c.Login(t.Context(), email, "pw", "c1", "1") }
	active := answer{200, `{"accountStatus":"ACTIVE"}`}
	for name, test := range map[string]struct {
		call    func(*Client) error
		answers map[string]answer // Other paths answer 200 with an empty object.
		failsAt string
		want    string
	}{
		"error repeating account data":    {requestCode, map[string]answer{userStatus: {503, email}}, userStatus, "HTTP 503"},
		"web page repeating account data": {requestCode, map[string]answer{userStatus: {200, "<p>" + email}}, userStatus, "unreadable"},
		"no challenge":                    {requestCode, map[string]answer{userStatus: active}, auth, "no login challenge"},
		"no token":                        {login, nil, verifyPath, "no access token"},
		"server error during login":       {login, map[string]answer{verifyPath: {500, email + " pw"}}, verifyPath, "HTTP 500"},
	} {
		t.Run(name, func(t *testing.T) {
			var last string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				last = r.URL.Path
				reply, ok := test.answers[last]
				if !ok {
					reply = answer{200, "{}"}
				}
				w.WriteHeader(reply.status)
				_, _ = w.Write([]byte(reply.body))
			}))
			c := New("DE")
			c.BaseURL = server.URL
			err := test.call(c)
			server.Close() // Also waits for the handler, which writes last.
			if last != test.failsAt {
				t.Errorf("failed at %s, want %s", last, test.failsAt)
			}
			if err == nil || !strings.Contains(err.Error(), test.want) || errors.Is(err, ErrRefused) {
				t.Fatalf("err = %v, want %q", err, test.want)
			}
			if strings.Contains(err.Error(), email) || strings.Contains(err.Error(), "pw") {
				t.Errorf("account data in %q", err)
			}
		})
	}
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	c := New("DE")
	c.BaseURL = server.URL
	if _, err := c.Devices(t.Context()); err == nil || !strings.Contains(err.Error(), "reach MyDyson") {
		t.Errorf("unreachable = %v", err)
	}
}

func TestChineseAccountsUseTheirOwnServer(t *testing.T) {
	if cn, de := New("CN").BaseURL, New("DE").BaseURL; cn != "https://appapi.cp.dyson.cn" || de != "https://appapi.cp.dyson.com" {
		t.Fatalf("servers = %s, %s", cn, de)
	}
}
