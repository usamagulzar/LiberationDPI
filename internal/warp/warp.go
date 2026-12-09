// Package warp registers a free Cloudflare WARP device natively (no wgcf
// download) and stores the WireGuard profile encrypted at rest.
package warp

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/usamagulzar/liberationdpi/internal/paths"
	"github.com/usamagulzar/liberationdpi/internal/secret"
)

// Profile is everything Mihomo needs for a WireGuard outbound to WARP.
type Profile struct {
	PrivateKey string `json:"privateKey"`
	PublicKey  string `json:"publicKey"` // Cloudflare's peer key
	IPv4       string `json:"ipv4"`
	Reserved   []int  `json:"reserved,omitempty"`
	DeviceID   string `json:"deviceId"`
	Created    string `json:"created"`
}

// The same endpoint and client identity wgcf uses. Cloudflare could change
// this at any time; registration failing only disables the WARP tier.
const (
	regURL        = "https://api.cloudflareclient.com/v0a1922/reg"
	clientUA      = "okhttp/3.12.1"
	clientVersion = "a-6.3-1922"
)

type regResponse struct {
	ID     string `json:"id"`
	Config struct {
		ClientID string `json:"client_id"`
		Peers    []struct {
			PublicKey string `json:"public_key"`
		} `json:"peers"`
		Interface struct {
			Addresses struct {
				V4 string `json:"v4"`
			} `json:"addresses"`
		} `json:"interface"`
	} `json:"config"`
}

var ipv4Re = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)

// Register creates a new WARP device. The private key is generated locally
// and never sent anywhere.
func Register(ctx context.Context, c *http.Client) (*Profile, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]string{
		"key":        base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		"install_id": "",
		"fcm_token":  "",
		"tos":        time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
		"type":       "Android",
		"model":      "PC",
		"locale":     "en_US",
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, regURL, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("User-Agent", clientUA)
	req.Header.Set("CF-Client-Version", clientVersion)
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("WARP registration: HTTP %d", resp.StatusCode)
	}
	return parse(raw, base64.StdEncoding.EncodeToString(priv.Bytes()))
}

func parse(raw []byte, privKey string) (*Profile, error) {
	var r regResponse
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	if len(r.Config.Peers) == 0 || r.Config.Peers[0].PublicKey == "" {
		return nil, errors.New("WARP registration: no peer in response")
	}
	v4 := strings.TrimSuffix(r.Config.Interface.Addresses.V4, "/32")
	if !ipv4Re.MatchString(v4) {
		return nil, errors.New("WARP registration: no IPv4 address in response")
	}
	p := &Profile{
		PrivateKey: privKey,
		PublicKey:  r.Config.Peers[0].PublicKey,
		IPv4:       v4,
		DeviceID:   r.ID,
		Created:    time.Now().UTC().Format(time.RFC3339),
	}
	// "reserved" bytes are the first three bytes of client_id; some networks
	// drop WARP handshakes without them.
	if b, err := base64.StdEncoding.DecodeString(r.Config.ClientID); err == nil && len(b) >= 3 {
		p.Reserved = []int{int(b[0]), int(b[1]), int(b[2])}
	}
	return p, nil
}

// Save encrypts and writes the profile.
func Save(p paths.Paths, prof *Profile) error {
	b, err := json.Marshal(prof)
	if err != nil {
		return err
	}
	enc, err := secret.Protect(b)
	if err != nil {
		return err
	}
	return paths.WriteFileAtomic(p.Warp, enc, 0o600)
}

// Load reads the saved profile, or nil if none exists.
func Load(p paths.Paths) (*Profile, error) {
	enc, err := os.ReadFile(p.Warp)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := secret.Unprotect(enc)
	if err != nil {
		return nil, err
	}
	var prof Profile
	if err := json.Unmarshal(b, &prof); err != nil {
		return nil, err
	}
	if prof.PrivateKey == "" || prof.PublicKey == "" || !ipv4Re.MatchString(prof.IPv4) {
		return nil, errors.New("saved WARP profile is incomplete")
	}
	return &prof, nil
}

// Endpoint is one WARP server/port combination. ISPs often block one UDP
// port but not another; the obfuscated variants send junk packets before the
// handshake (AmneziaWG-style), which defeats simple WireGuard fingerprinting.
type Endpoint struct {
	Name   string
	Server string
	Port   int
	Obf    bool
}

// Endpoints is the set the WARP-Auto group races.
var Endpoints = []Endpoint{
	{"WARP-2408", "162.159.192.1", 2408, false},
	{"WARP-500", "162.159.192.1", 500, false},
	{"WARP-4500", "162.159.192.1", 4500, false},
	{"WARP-1701", "162.159.192.1", 1701, false},
	{"WARP-alt-2408", "162.159.195.1", 2408, false},
	{"WARP-obf-2408", "162.159.192.1", 2408, true},
	{"WARP-obf-4500", "162.159.192.1", 4500, true},
}
