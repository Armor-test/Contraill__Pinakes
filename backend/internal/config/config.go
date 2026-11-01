package config

import "os"

type Config struct {
	Addr     string // HTTP listen address
	MongoURI string
	MongoDB  string
	WebDir   string // built SPA directory; empty disables static serving
}

func FromEnv() Config {
	return Config{
		Addr:     env("PINAKES_ADDR", ":8080"),
		MongoURI: env("PINAKES_MONGO_URI", "mongodb://localhost:27017/?directConnection=true"),
		MongoDB:  env("PINAKES_MONGO_DB", "pinakes"),
		WebDir:   os.Getenv("PINAKES_WEB_DIR"),
	}
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
