package config

import (
	"os"
	"strings"
	"testing"
)

func TestMongoConnURI(t *testing.T) {
	c := Config{MongoURI: "mongodb://mongo:27017/?replicaSet=rs0"}
	if got, _ := c.MongoConnURI(); got != c.MongoURI {
		t.Fatalf("no credentials: %s", got)
	}
	c.MongoUsername, c.MongoPassword = "pinakes", "p@ss:w/rd?#"
	got, err := c.MongoConnURI()
	if err != nil {
		t.Fatal(err)
	}
	want := "mongodb://pinakes:p%40ss%3Aw%2Frd%3F%23@mongo:27017/?authSource=admin&replicaSet=rs0"
	if got != want {
		t.Fatalf("got  %s\\nwant %s", got, want)
	}
}

func TestFromEnvReadsEverySetting(t *testing.T) {
	for k, v := range map[string]string{
		"PINAKES_MONGO_USERNAME": "u", "PINAKES_MONGO_PASSWORD": "p", "PINAKES_APP_URL": "https://a.example/",
		"PINAKES_OAUTH_REDIRECT_URL": "https://a.example/api/v1/drive/callback", "PINAKES_SHARE_BASE_URL": "https://s.example",
		"PINAKES_TRUSTED_PROXIES": "10.0.0.0/8", "PINAKES_CLIENT_IP_HEADER": "X-Forwarded-For",
		"PINAKES_GOOGLE_CLIENT_ID": "id", "PINAKES_GOOGLE_CLIENT_SECRET": "secret", "PINAKES_DATA_DIR": "/d",
	} {
		t.Setenv(k, v)
	}
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.MongoUsername != "u" || c.MongoPassword != "p" || c.AppURL != "https://a.example" || c.OAuthRedirectURL != "https://a.example/api/v1/drive/callback" ||
		c.ShareBaseURL != "https://s.example" || len(c.TrustedProxies) != 1 || c.ClientIPHeader != "X-Forwarded-For" ||
		c.GoogleID != "id" || c.GoogleSecret != "secret" || c.DataDir != "/d" {
		t.Fatalf("FromEnv dropped a setting: %+v", c)
	}
}

func TestFromEnvRejectsBadSettings(t *testing.T) {
	for key, val := range map[string]string{
		"PINAKES_DAILY_EGRESS_BYTES": "900GiB",
		"PINAKES_COOKIE_SECURE":      "yes",
		"PINAKES_APP_URL":            "pinakes.local:8080",
		"PINAKES_OAUTH_REDIRECT_URL": "http://localhost:8080/callback",
		"PINAKES_GOOGLE_CLIENT_ID":   "only-the-id.apps.googleusercontent.com",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, val)
			if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("%s=%q accepted: %v", key, val, err)
			}
		})
	}
	if _, err := FromEnv(); err != nil {
		t.Fatalf("defaults must be valid: %v", err)
	}
}

func TestSecretsFromFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/mongo", []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PINAKES_MONGO_PASSWORD_FILE", dir+"/mongo")
	t.Setenv("PINAKES_GOOGLE_CLIENT_ID_FILE", dir+"/not-yet") // optional, absent
	t.Setenv("PINAKES_GOOGLE_CLIENT_SECRET_FILE", dir+"/not-yet")
	c, err := FromEnv()
	if err != nil || c.MongoPassword != "from-file" || c.GoogleID != "" {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv("PINAKES_MONGO_PASSWORD", "from-env") // the variable wins
	if c, _ := FromEnv(); c.MongoPassword != "from-env" {
		t.Fatal(c.MongoPassword)
	}
}
