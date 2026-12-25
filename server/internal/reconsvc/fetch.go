package reconsvc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// Fetcher downloads a source file (a scheduled export on GCS / S3 / a shop's admin API, a signed URL).
// The service runs it on behalf of whoever configured the project, so by default it refuses to
// connect to loopback, private, link-local (cloud metadata) and other internal addresses. The
// check runs on the address actually dialled, after DNS resolution and on every redirect.
type Fetcher struct {
	AllowPrivate bool
	MaxBytes     int64         // default 200 MB
	Timeout      time.Duration // default 2 minutes
}

var cgnat = mustCIDR("100.64.0.0/10")

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// Internal says whether ip is an address a fetch must not reach.
func Internal(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() || cgnat.Contains(ip)
}

var errInternal = errors.New("refusing to fetch from an internal address (start the server with -recon-allow-private to allow it)")

// IsInternal says whether a request failed because the address is one SafeClient must not reach.
func IsInternal(err error) bool { return errors.Is(err, errInternal) }

func (f *Fetcher) client() *http.Client {
	timeout := f.Timeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	return SafeClient(f.AllowPrivate, timeout)
}

// SafeClient fetches addresses other people chose. Unless allowPrivate is set it connects to public addresses only.
func SafeClient(allowPrivate bool, timeout time.Duration) *http.Client {
	d := &net.Dialer{Timeout: 15 * time.Second}
	if !allowPrivate {
		d.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || Internal(ip) {
				return errInternal
			}
			return nil
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DialContext: d.DialContext, Proxy: nil, TLSHandshakeTimeout: 15 * time.Second},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("redirect to a non-http URL")
			}
			return nil
		},
	}
}

// Fetch saves the body of raw to dst.
func (f *Fetcher) Fetch(ctx context.Context, raw, dst string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("source URL must be http(s)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "tagproof-server")
	resp, err := f.client().Do(req)
	if err != nil {
		if errors.Is(err, errInternal) {
			return errInternal
		}
		return fmt.Errorf("download %s: %v", Redact(raw), cleanErr(err, raw))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", Redact(raw), resp.StatusCode)
	}
	max := f.MaxBytes
	if max == 0 {
		max = 200 << 20
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(resp.Body, max+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("download %s: %v", Redact(raw), cleanErr(err, raw))
	}
	if n > max {
		os.Remove(dst)
		return fmt.Errorf("download %s: larger than %d MB", Redact(raw), max>>20)
	}
	return nil
}

// cleanErr keeps signed query strings and passwords out of error messages.
func cleanErr(err error, raw string) string {
	return strings.ReplaceAll(err.Error(), raw, Redact(raw))
}

// Redact shows a source URL without what usually carries credentials: user info and query values.
func Redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid URL)"
	}
	if u.User != nil {
		u.User = url.User("***")
	}
	if u.RawQuery != "" {
		q := u.Query()
		for k := range q {
			q.Set(k, "***")
		}
		u.RawQuery = strings.ReplaceAll(q.Encode(), "%2A%2A%2A", "***")
	}
	return u.String()
}
