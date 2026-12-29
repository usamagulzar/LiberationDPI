// Package probe tests whether sites are reachable over a given path, and
// measures exit speed.
package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Result of one reachability test.
type Result struct {
	OK    bool   `json:"ok"`
	Code  int    `json:"code,omitempty"` // HTTP status when OK
	Ms    int    `json:"ms"`
	Error string `json:"error,omitempty"`
}

// Reach does an HTTPS GET to the domain and counts any HTTP response as
// reachable. Blocking shows up as resets, timeouts or TLS failures; because
// the request is HTTPS an ISP cannot fake a successful answer.
func Reach(ctx context.Context, c *http.Client, domain string) Result {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	start := time.Now()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/", nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) LiberationDPI-probe")
	resp, err := c.Do(req)
	if err != nil {
		return Result{Ms: int(time.Since(start).Milliseconds()), Error: shortErr(err)}
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	return Result{OK: true, Code: resp.StatusCode, Ms: int(time.Since(start).Milliseconds())}
}

func shortErr(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "reset"):
		return "connection reset (typical DPI block)"
	case errors.Is(err, context.DeadlineExceeded) || strings.Contains(s, "timeout"):
		return "timed out"
	case strings.Contains(s, "certificate"):
		return "certificate error (possible interception)"
	case strings.Contains(s, "no such host") || strings.Contains(s, "DNS"):
		return "DNS lookup failed"
	}
	if len(s) > 140 {
		s = s[:140]
	}
	return s
}

func baseTransport() *http.Transport {
	return &http.Transport{
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     true,
	}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// DirectClient connects without any proxy. If useDoH is true hostnames are
// resolved over DNS-over-HTTPS so ISP DNS poisoning does not skew results.
func DirectClient(useDoH bool) *http.Client {
	tr := baseTransport()
	tr.Proxy = nil
	d := &net.Dialer{Timeout: 8 * time.Second}
	if useDoH {
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			if net.ParseIP(host) == nil {
				ips, err := LookupDoH(ctx, host)
				if err != nil {
					return nil, err
				}
				var last error
				for _, ip := range ips {
					c, err := d.DialContext(ctx, network, net.JoinHostPort(ip, port))
					if err == nil {
						return c, nil
					}
					last = err
				}
				return nil, last
			}
			return d.DialContext(ctx, network, addr)
		}
	} else {
		tr.DialContext = d.DialContext
	}
	return &http.Client{Transport: tr, CheckRedirect: noRedirect}
}

// ProxyClient sends traffic through a local Mihomo HTTP/SOCKS port.
func ProxyClient(port int) *http.Client {
	tr := baseTransport()
	u, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	tr.Proxy = http.ProxyURL(u)
	return &http.Client{Transport: tr, CheckRedirect: noRedirect}
}

// Speed downloads from Cloudflare's speed endpoint through c and returns Mbps.
func Speed(ctx context.Context, c *http.Client, bytesWanted int) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("https://speed.cloudflare.com/__down?bytes=%d", bytesWanted), nil)
	start := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	el := time.Since(start).Seconds()
	if n == 0 {
		return 0, err
	}
	return float64(n*8) / el / 1e6, nil // partial downloads still give a figure
}

// --- minimal DNS-over-HTTPS (RFC 8484) A-record lookup ---

var dohServers = []string{"https://1.1.1.1/dns-query", "https://8.8.8.8/dns-query"}

var dohClient = &http.Client{
	Timeout:   6 * time.Second,
	Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}},
}

// LookupDoH resolves IPv4 addresses for host.
func LookupDoH(ctx context.Context, host string) ([]string, error) {
	q, err := BuildQuery(host)
	if err != nil {
		return nil, err
	}
	var last error
	for _, srv := range dohServers {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv, bytes.NewReader(q))
		req.Header.Set("Content-Type", "application/dns-message")
		req.Header.Set("Accept", "application/dns-message")
		resp, err := dohClient.Do(req)
		if err != nil {
			last = err
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			last = fmt.Errorf("DoH HTTP %d", resp.StatusCode)
			continue
		}
		ips, err := ParseA(body)
		if err == nil && len(ips) > 0 {
			return ips, nil
		}
		last = err
		if last == nil {
			last = errors.New("DNS: no A records")
		}
	}
	return nil, last
}

// BuildQuery encodes a DNS query for an A record.
func BuildQuery(host string) ([]byte, error) {
	host = strings.TrimSuffix(host, ".")
	var b bytes.Buffer
	hdr := make([]byte, 12)
	binary.BigEndian.PutUint16(hdr[0:], uint16(rand.IntN(65536)))
	binary.BigEndian.PutUint16(hdr[2:], 0x0100) // recursion desired
	binary.BigEndian.PutUint16(hdr[4:], 1)      // one question
	b.Write(hdr)
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 {
			return nil, fmt.Errorf("bad hostname %q", host)
		}
		b.WriteByte(byte(len(label)))
		b.WriteString(label)
	}
	b.Write([]byte{0, 0, 1, 0, 1}) // root, type A, class IN
	return b.Bytes(), nil
}

// ParseA extracts A records from a DNS response.
func ParseA(msg []byte) ([]string, error) {
	if len(msg) < 12 {
		return nil, errors.New("DNS: short message")
	}
	if rcode := msg[3] & 0x0f; rcode != 0 {
		return nil, fmt.Errorf("DNS: rcode %d", rcode)
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	an := int(binary.BigEndian.Uint16(msg[6:]))
	off := 12
	var err error
	for i := 0; i < qd; i++ {
		if off, err = skipName(msg, off); err != nil {
			return nil, err
		}
		off += 4
	}
	var ips []string
	for i := 0; i < an; i++ {
		if off, err = skipName(msg, off); err != nil {
			return nil, err
		}
		if off+10 > len(msg) {
			return nil, errors.New("DNS: truncated answer")
		}
		typ := binary.BigEndian.Uint16(msg[off:])
		rdlen := int(binary.BigEndian.Uint16(msg[off+8:]))
		off += 10
		if off+rdlen > len(msg) {
			return nil, errors.New("DNS: truncated rdata")
		}
		if typ == 1 && rdlen == 4 {
			ips = append(ips, net.IP(msg[off:off+4]).String())
		}
		off += rdlen
	}
	return ips, nil
}

func skipName(msg []byte, off int) (int, error) {
	for {
		if off >= len(msg) {
			return 0, errors.New("DNS: bad name")
		}
		l := int(msg[off])
		switch {
		case l == 0:
			return off + 1, nil
		case l&0xC0 == 0xC0:
			return off + 2, nil
		default:
			off += l + 1
		}
	}
}

// Body fetches a URL and returns up to max bytes of the response body.
func Body(ctx context.Context, c *http.Client, url string, max int64) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) LiberationDPI-probe")
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, max))
	return string(b), nil
}
