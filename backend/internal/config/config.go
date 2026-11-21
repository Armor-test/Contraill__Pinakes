package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Addr     string // HTTP listen address
	MongoURI string
	MongoDB  string
	// Optional credentials, kept out of the URI so passwords need no escaping.
	MongoUsername string
	MongoPassword string
	WebDir        string // built SPA directory; empty disables static serving

	CookieSecure   bool   // false only for plain-HTTP LAN access without TLS
	ClientIPHeader string // e.g. CF-Connecting-IP; honoured only from TrustedProxies
	TrustedProxies []netip.Prefix
	DefaultQuota   int64 // bytes for newly registered users

	DataDir string // persistent app data (master key)

	// The three URLs are independent and only affect links and redirects;
	// changing them never touches stored data, OAuth tokens or keys.
	AppURL           string // where users open the web UI; optional
	OAuthRedirectURL string // registered in the Google OAuth client
	ShareBaseURL     string // base for public share links; optional, falls back to AppURL, then the browser's origin

	GoogleID     string
	GoogleSecret string

	// DailyEgressBytes caps bytes downloaded from Google per UTC day (default
	// 900 GiB, below Google's 1 TB/day/project billing threshold; -1 disables).
	DailyEgressBytes int64
}

// FromEnv reads the configuration; only malformed values are errors.
func FromEnv() (Config, error) {
	proxies, err := ParsePrefixes(os.Getenv("PINAKES_TRUSTED_PROXIES"))
	if err != nil {
		return Config{}, fmt.Errorf("PINAKES_TRUSTED_PROXIES: %w", err)
	}
	var fileErrs []error
	secret := func(key string) string {
		v, err := fromFile(key)
		if err != nil {
			fileErrs = append(fileErrs, err)
		}
		return v
	}
	c := Config{
		TrustedProxies:   proxies,
		Addr:             env("PINAKES_ADDR", ":8080"),
		MongoURI:         env("PINAKES_MONGO_URI", "mongodb://localhost:27017/?directConnection=true"),
		MongoDB:          env("PINAKES_MONGO_DB", "pinakes"),
		MongoUsername:    os.Getenv("PINAKES_MONGO_USERNAME"),
		MongoPassword:    secret("PINAKES_MONGO_PASSWORD"),
		WebDir:           os.Getenv("PINAKES_WEB_DIR"),
		CookieSecure:     env("PINAKES_COOKIE_SECURE", "true") != "false",
		ClientIPHeader:   os.Getenv("PINAKES_CLIENT_IP_HEADER"),
		DefaultQuota:     envInt("PINAKES_DEFAULT_QUOTA_BYTES", 5<<30),
		DataDir:          env("PINAKES_DATA_DIR", "/data"),
		AppURL:           strings.TrimSuffix(os.Getenv("PINAKES_APP_URL"), "/"),
		OAuthRedirectURL: env("PINAKES_OAUTH_REDIRECT_URL", "http://localhost:8080/api/v1/drive/callback"),
		ShareBaseURL:     strings.TrimSuffix(os.Getenv("PINAKES_SHARE_BASE_URL"), "/"),
		GoogleID:         secret("PINAKES_GOOGLE_CLIENT_ID"),
		GoogleSecret:     secret("PINAKES_GOOGLE_CLIENT_SECRET"),
		DailyEgressBytes: envInt("PINAKES_DAILY_EGRESS_BYTES", 0),
	}
	return c, errors.Join(append(fileErrs, c.validate())...)
}

// fromFile returns $KEY, or else the trimmed content of the file named by
// $KEY_FILE (Docker-secrets style). A missing file means "not set", so an
// optional secret such as the Google client can be added later.
func fromFile(key string) (string, error) {
	if v := os.Getenv(key); v != "" {
		return v, nil
	}
	path := os.Getenv(key + "_FILE")
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%s_FILE: %w", key, err)
	}
	return strings.TrimSpace(string(b)), nil
}

// validate rejects settings that would otherwise fail later and quietly: a
// number that silently fell back to its default, a URL Google or browsers
// can't use, half an OAuth client.
func (c Config) validate() error {
	var errs []error
	for _, key := range []string{"PINAKES_DEFAULT_QUOTA_BYTES", "PINAKES_DAILY_EGRESS_BYTES"} {
		if v := os.Getenv(key); v != "" {
			if _, err := strconv.ParseInt(v, 10, 64); err != nil {
				errs = append(errs, fmt.Errorf("%s=%q is not a whole number of bytes", key, v))
			}
		}
	}
	if v := os.Getenv("PINAKES_COOKIE_SECURE"); v != "" && v != "true" && v != "false" {
		errs = append(errs, fmt.Errorf("PINAKES_COOKIE_SECURE must be true or false, not %q", v))
	}
	if c.DefaultQuota < -1 {
		errs = append(errs, errors.New("PINAKES_DEFAULT_QUOTA_BYTES must be -1 (unlimited) or more"))
	}
	for key, v := range map[string]string{"PINAKES_APP_URL": c.AppURL, "PINAKES_SHARE_BASE_URL": c.ShareBaseURL, "PINAKES_OAUTH_REDIRECT_URL": c.OAuthRedirectURL} {
		if v == "" {
			continue
		}
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s=%q must be an absolute http(s) URL", key, v))
		}
	}
	if c.OAuthRedirectURL != "" && !strings.HasSuffix(c.OAuthRedirectURL, "/api/v1/drive/callback") {
		errs = append(errs, fmt.Errorf("PINAKES_OAUTH_REDIRECT_URL must end with /api/v1/drive/callback (got %q)", c.OAuthRedirectURL))
	}
	if (c.GoogleID == "") != (c.GoogleSecret == "") {
		errs = append(errs, errors.New("set both PINAKES_GOOGLE_CLIENT_ID and PINAKES_GOOGLE_CLIENT_SECRET, or neither"))
	}
	return errors.Join(errs...)
}

// ParsePrefixes parses a comma-separated list of IPs and CIDR ranges.
func ParsePrefixes(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(list, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if p, err := netip.ParsePrefix(item); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("%q is neither an IP nor a CIDR range", item)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int64) int64 {
	if n, err := strconv.ParseInt(os.Getenv(key), 10, 64); err == nil {
		return n
	}
	return def
}

// MongoConnURI returns MongoURI with the configured credentials (authSource
// admin) filled in, or MongoURI unchanged when no username is set.
func (c Config) MongoConnURI() (string, error) {
	if c.MongoUsername == "" {
		return c.MongoURI, nil
	}
	u, err := url.Parse(c.MongoURI)
	if err != nil {
		return "", fmt.Errorf("PINAKES_MONGO_URI: %w", err)
	}
	u.User = url.UserPassword(c.MongoUsername, c.MongoPassword)
	q := u.Query()
	if q.Get("authSource") == "" {
		q.Set("authSource", "admin")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
