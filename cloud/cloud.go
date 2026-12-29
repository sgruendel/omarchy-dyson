// Package cloud reads the purifier's local password from a MyDyson account.
// It is only used by the login command; nothing here runs in the background.
package cloud

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxResponseBytes = 4 << 20

var (
	ErrAccount     = errors.New("MyDyson has no active account for this email and country")
	ErrRefused     = errors.New("MyDyson refused the password or code")
	errCredentials = errors.New("MyDyson returned local credentials in an unknown format")
)

// userAgent is what the MyDyson app sends. Since October 2026 Dyson's front
// end answers some others, such as "android client", with HTTP 429 however
// long one waits (github.com/cmgrayb/libdyson-rest/pull/232).
const userAgent = "DysonLink/205298 Darwin/27.0.0"

// defaultWait applies when a 429 names no time. Limits on requesting codes
// were seen to clear within 16 minutes, those on checking codes take an hour.
const (
	defaultWait = 20 * time.Minute
	verifyWait  = time.Hour
	verifyPath  = "/v3/userregistration/email/verify"
)

// RateLimitError is HTTP 429. It says what is needed to tell a limit that
// passes from a client that Dyson blocks.
type RateLimitError struct {
	Step       string
	Until      time.Time
	Cloudflare bool // error 1015, from the front end rather than the API
}

func (e *RateLimitError) Error() string {
	source := "HTTP 429"
	if e.Cloudflare {
		source = "HTTP 429, Cloudflare error 1015"
	}
	return fmt.Sprintf("Dyson is limiting sign-ins (%s at %s).\nDo not try again before %s: an earlier try can extend the limit.",
		source, e.Step, e.Until.Format("15:04"))
}

func rateLimit(step string, response *http.Response) error {
	wait := defaultWait
	if step == verifyPath {
		wait = verifyWait
	}
	if seconds, err := strconv.Atoi(response.Header.Get("Retry-After")); err == nil && seconds > 0 && seconds <= 24*3600 {
		wait = time.Duration(seconds) * time.Second
	}
	// Rounded up, since the message shows no seconds.
	until := time.Now().Add(wait + time.Minute)
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	return &RateLimitError{Step: step, Until: until, Cloudflare: bytes.Contains(body, []byte("1015"))}
}

type Client struct {
	HTTP    *http.Client
	BaseURL string
	country string
	auth    string
}

// Device is a product registered to the account.
type Device struct {
	Serial           string `json:"Serial"`
	Name             string `json:"Name"`
	ProductType      string `json:"ProductType"`
	LocalCredentials string `json:"LocalCredentials"`
}

func New(country string) *Client {
	base := "https://appapi.cp.dyson.com"
	if country == "CN" {
		base = "https://appapi.cp.dyson.cn"
	}
	return &Client{HTTP: &http.Client{Timeout: 30 * time.Second}, BaseURL: base, country: country}
}

// RequestCode has MyDyson email a one-time code and returns the challenge the
// code belongs to.
func (c *Client) RequestCode(ctx context.Context, email string) (string, error) {
	// The API ignores clients that have not asked for the version first.
	if err := c.call(ctx, http.MethodGet, "/v1/provisioningservice/application/Android/version", nil, nil, nil); err != nil {
		return "", err
	}
	body := map[string]string{"email": email}
	var status struct {
		AccountStatus string `json:"accountStatus"`
	}
	if err := c.call(ctx, http.MethodPost, "/v3/userregistration/email/userstatus",
		url.Values{"country": {c.country}}, body, &status); err != nil {
		return "", err
	}
	if status.AccountStatus != "ACTIVE" {
		return "", ErrAccount
	}
	var challenge struct {
		ID string `json:"challengeId"`
	}
	if err := c.call(ctx, http.MethodPost, "/v3/userregistration/email/auth",
		url.Values{"country": {c.country}, "culture": {"en-US"}}, body, &challenge); err != nil {
		return "", err
	}
	if challenge.ID == "" {
		return "", errors.New("MyDyson returned no login challenge")
	}
	return challenge.ID, nil
}

// Login finishes the challenge. The token stays in memory only.
func (c *Client) Login(ctx context.Context, email, password, challenge, code string) error {
	var token struct {
		Token string `json:"token"`
		Type  string `json:"tokenType"`
	}
	err := c.call(ctx, http.MethodPost, verifyPath,
		url.Values{"country": {c.country}, "culture": {"en-US"}}, map[string]string{
			"email": email, "password": password, "challengeId": challenge, "otpCode": code,
		}, &token)
	if status, ok := errors.AsType[statusError](err); ok && (status == 400 || status == 401) {
		return ErrRefused
	}
	if err != nil {
		return err
	}
	if token.Token == "" {
		return errors.New("MyDyson returned no access token")
	}
	if token.Type == "" {
		token.Type = "Bearer"
	}
	c.auth = token.Type + " " + token.Token
	return nil
}

func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var devices []Device
	err := c.call(ctx, http.MethodGet, "/v2/provisioningservice/manifest", nil, nil, &devices)
	return devices, err
}

type statusError int

func (e statusError) Error() string { return fmt.Sprintf("MyDyson answered with HTTP %d", int(e)) }

func (c *Client) call(ctx context.Context, method, path string, query url.Values, body, result any) error {
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(data)
	}
	target := c.BaseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	request, err := http.NewRequestWithContext(ctx, method, target, payload)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", userAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if c.auth != "" {
		request.Header.Set("Authorization", c.auth)
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return fmt.Errorf("reach MyDyson: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests {
		return rateLimit(path, response)
	}
	// Bodies may repeat account data, so errors carry only the status.
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return statusError(response.StatusCode)
	}
	if result == nil {
		return nil
	}
	if err := json.UnmarshalRead(io.LimitReader(response.Body, maxResponseBytes), result); err != nil {
		return errors.New("MyDyson sent an unreadable answer")
	}
	return nil
}

// LocalPassword decrypts the MQTT password. Every Dyson app uses the same
// key (bytes 1 to 32) and an all-zero IV.
func (d Device) LocalPassword() (string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(d.LocalCredentials))
	if err != nil || len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return "", errCredentials
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	cipher.NewCBCDecrypter(block, make([]byte, aes.BlockSize)).CryptBlocks(data, data)
	padding := int(data[len(data)-1])
	if padding < 1 || padding > aes.BlockSize {
		return "", errCredentials
	}
	var credentials struct {
		Password string `json:"apPasswordHash"`
	}
	if err := json.Unmarshal(data[:len(data)-padding], &credentials); err != nil || credentials.Password == "" {
		return "", errCredentials
	}
	return credentials.Password, nil
}
