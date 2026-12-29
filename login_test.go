package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"omarchy-dyson/cloud"
	"omarchy-dyson/dyson/dysontest"
	"omarchy-dyson/storage"
)

// {"apPasswordHash":"local-password"}, encrypted as MyDyson does.
const localCredentials = "juMwpAl06WHHsg7JAUz6XcDWalCcah2gs/zCzxbQRd3+Nk3gI1SZMyz3cv2QPDyR"

// myDyson is an account with one HJ10. It accepts the password "secret" with
// the code "123456".
func myDyson(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/provisioningservice/application/Android/version":
			fmt.Fprint(w, `"5.0"`)
		case "/v3/userregistration/email/userstatus":
			if r.URL.Query().Get("country") != "DE" {
				t.Errorf("country = %q", r.URL.Query().Get("country"))
			}
			fmt.Fprint(w, `{"accountStatus":"ACTIVE"}`)
		case "/v3/userregistration/email/auth":
			fmt.Fprint(w, `{"challengeId":"c1"}`)
		case "/v3/userregistration/email/verify":
			var body map[string]string
			if json.UnmarshalRead(r.Body, &body) != nil || body["password"] != "secret" || body["otpCode"] != "123456" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			fmt.Fprint(w, `{"token":"account-token"}`)
		case "/v2/provisioningservice/manifest":
			fmt.Fprintf(w, `[{"Serial":%q,"Name":"Office","ProductType":"897","LocalCredentials":%q}]`,
				dysontest.Serial, localCredentials)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSignIn(t *testing.T) {
	server := myDyson(t)
	for name, test := range map[string]struct {
		typed     string
		storeErr  error
		wantErr   string
		wantSaved bool
	}{
		"success":        {typed: "me@example.com\nde\n123456\n", wantSaved: true},
		"wrong code":     {typed: "me@example.com\nde\n000000\n", wantErr: cloud.ErrRefused.Error()},
		"no email":       {typed: "\nde\n", wantErr: "email address"},
		"bad country":    {typed: "me@example.com\nGermany\n", wantErr: "country code"},
		"closed input":   {typed: "me@example.com\n", wantErr: "EOF"},
		"locked keyring": {typed: "me@example.com\nde\n123456\n", storeErr: errors.New("keyring is locked"), wantErr: "locked"},
	} {
		t.Run(name, func(t *testing.T) {
			a := testApp(t, dysontest.Start(t))
			var out bytes.Buffer
			stored := map[string]string{}
			err := signIn(t.Context(), a, "", dialog{
				in: bufio.NewReader(strings.NewReader(test.typed)), out: &out,
				hidden: func(string) ([]byte, error) { return []byte("secret"), nil },
				account: func(country string) *cloud.Client {
					c := cloud.New(country)
					c.BaseURL = server.URL
					return c
				},
				store: func(_ context.Context, serial, password string) error {
					if test.storeErr == nil {
						stored[serial] = password
					}
					return test.storeErr
				},
			})
			if test.wantErr == "" && err != nil || test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
				t.Fatalf("err = %v, want %q", err, test.wantErr)
			}
			var saved Config
			if err := storage.Load(a.configPath, &saved); err != nil {
				t.Fatal(err)
			}
			if !test.wantSaved {
				if len(stored) != 0 || saved != (Config{}) {
					t.Fatalf("saved %v and %+v despite the error", stored, saved)
				}
				return
			}
			if stored[dysontest.Serial] != dysontest.Password || saved != (Config{Serial: dysontest.Serial, Name: "Office"}) {
				t.Fatalf("saved %v and %+v", stored, saved)
			}
			if !strings.Contains(out.String(), `"Office" at 127.0.0.1`) {
				t.Errorf("connection not tested:\n%s", &out)
			}
			file, err := os.ReadFile(a.configPath)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{"secret", "account-token", dysontest.Password} {
				if strings.Contains(string(file)+out.String(), secret) {
					t.Errorf("%q was shown or written to device.json", secret)
				}
			}
		})
	}
}
