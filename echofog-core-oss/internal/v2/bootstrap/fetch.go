package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/releasekeys"
)

// The places of the signed list (bootstrap-list.md section 4). They carry no trust: only a list
// signed by a list key is accepted.
var defaultSites = []string{
	"https://echofog.xyz/.well-known/echofog/entries.bin",
	"https://admiralcore.github.io/echofog/.well-known/echofog/entries.bin",
}

const (
	siteTimeout   = 15 * time.Second
	siteRedirects = 3
)

// DefaultSites are the places of the signed list, in the order to try.
func DefaultSites() []string { return slices.Clone(defaultSites) }

// ListKeys is the key set the signed list is trusted under, separate from the release keys
// (bootstrap-list.md section 3). Empty in the OSS source build. init fills it from listKeysSpec.
var ListKeys []keys.AKey

// listKeysSpec is the build-time list key set: Ed25519 public keys separated by commas, 1 to 5:
//
//	-ldflags "-X github.com/echofog/echofog-core/internal/v2/bootstrap.listKeysSpec=..."
var listKeysSpec string

var buildListKeys []keys.AKey

func init() {
	buildListKeys = releasekeys.MustParseSpec("bootstrap list", listKeysSpec)
	if len(buildListKeys) > MaxListKeys {
		panic("bootstrap list: more than 5 keys")
	}
	ListKeys = buildListKeys
}

// MaxListKeys is the most list keys a build carries.
const MaxListKeys = 5

// BuildListKeys are the list keys compiled into the build.
func BuildListKeys() []keys.AKey { return slices.Clone(buildListKeys) }

var errNoSite = errors.New("bootstrap: no site gave a usable list")

// Fetch asks the sites in order and offers each answer until one is accepted. It returns the
// 1-based number of that site, or 0 and an error that names no address. The request carries
// nothing of the profile; hc supplies the TLS shape and the proxy.
func Fetch(ctx context.Context, hc *http.Client, sites []string, offer func([]byte) error) (int, error) {
	if hc == nil {
		return 0, errNoSite
	}
	c := *hc
	c.Jar = nil
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > siteRedirects {
			return errors.New("bootstrap: redirect refused")
		}
		return nil
	}
	var last error = errNoSite
	for i, site := range sites {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		raw, err := fetchOne(ctx, &c, site)
		if err == nil {
			err = offer(raw)
		}
		if err == nil {
			return i + 1, nil
		}
		// the class only: the text of a fetch error names the address
		if errors.Is(err, ErrListStale) || errors.Is(err, ErrListSignature) || errors.Is(err, ErrListExpired) {
			last = fmt.Errorf("%w: %w", errNoSite, err)
		}
	}
	return 0, last
}

func fetchOne(ctx context.Context, c *http.Client, site string) ([]byte, error) {
	u, err := url.Parse(site)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.User != nil {
		return nil, errNoSite
	}
	ctx, cancel := context.WithTimeout(ctx, siteTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errNoSite
	}
	// the TLS client looks like a browser; the default Go user agent would contradict it
	req.Header.Set("User-Agent", "Mozilla/5.0")
	resp, err := c.Do(req)
	if err != nil {
		return nil, errNoSite
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > ListMaxBytes {
		return nil, errNoSite
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, ListMaxBytes+1))
	if err != nil || len(body) > ListMaxBytes {
		return nil, errNoSite
	}
	return body, nil
}
