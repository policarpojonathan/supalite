package config

import (
	"os"
	"strconv"
)

type Config struct {
	Port          string
	BindHost      string
	DBPath        string
	AdminPassword string
	EnableRESTAPI bool
	JWTSecret     string
}

func Load() Config {
	return Config{
		Port:          env("PORT", "3000"),
		BindHost:      env("BIND_HOST", "0.0.0.0"),
		DBPath:        env("DB_PATH", "/app/data/database.db"),
		AdminPassword: env("ADMIN_PASSWORD", "admin"),
		EnableRESTAPI: envBool("ENABLE_REST_API", true),
		JWTSecret:     env("JWT_SECRET", "dev-only-secret"),
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(v)
	if err != nil {
		return fallback
	}
	return parsed
}
