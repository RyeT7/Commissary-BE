package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Env               Env
	HTTPAddr          string
	GRPCAddr          string
	BlobDir              string
	DatabaseURL          string
	MigrationDatabaseURL string
	AllowedOrigin     string
	SecureCookies     bool
	MaxUploadBytes    int64
	ViewSalt          string
	ViewSaltGenerated bool
	WorkerCount       int
	FFmpegPath        string
	FFprobePath       string
	TranscodeTmpDir   string
}

func Default() Config {
	return Config{
		Env:               EnvDevelopment,
		HTTPAddr:          ":8080",
		GRPCAddr:          ":9090",
		BlobDir:           "./data/blobs",
		AllowedOrigin:     "http://localhost:5173",
		SecureCookies:     false,
		MaxUploadBytes:    2 << 30,
		ViewSalt:          randomSalt(),
		ViewSaltGenerated: true,
		WorkerCount:       2,
		FFmpegPath:        "ffmpeg",
		FFprobePath:       "ffprobe",
	}
}

func FromEnv() Config {
	cfg := Default()
	cfg.Env = CurrentEnv()
	if cfg.Env == EnvProduction {
		cfg.SecureCookies = true
	}
	if v := os.Getenv("HTTP_ADDR"); v != "" {
		cfg.HTTPAddr = v
	}
	if v := os.Getenv("GRPC_ADDR"); v != "" {
		cfg.GRPCAddr = v
	}
	if v := os.Getenv("BLOB_DIR"); v != "" {
		cfg.BlobDir = v
	}
	if v := os.Getenv("DATABASE_URL"); v != "" {
		cfg.DatabaseURL = v
	}
	if v := os.Getenv("MIGRATION_DATABASE_URL"); v != "" {
		cfg.MigrationDatabaseURL = v
	}
	if v := os.Getenv("ALLOWED_ORIGIN"); v != "" {
		cfg.AllowedOrigin = v
	}
	if v, ok := os.LookupEnv("COOKIE_SECURE"); ok {
		cfg.SecureCookies = v == "true" || v == "1"
	}
	if v := os.Getenv("MAX_UPLOAD_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.MaxUploadBytes = n
		}
	}
	if v := os.Getenv("VIEW_SALT"); v != "" {
		cfg.ViewSalt = v
		cfg.ViewSaltGenerated = false
	}
	if v := os.Getenv("WORKER_COUNT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.WorkerCount = n
		}
	}
	if v := os.Getenv("FFMPEG_PATH"); v != "" {
		cfg.FFmpegPath = v
	}
	if v := os.Getenv("FFPROBE_PATH"); v != "" {
		cfg.FFprobePath = v
	}
	if v := os.Getenv("TRANSCODE_TMP_DIR"); v != "" {
		cfg.TranscodeTmpDir = v
	}
	return cfg
}

func (c Config) Warnings() []string {
	if c.Env != EnvProduction {
		return nil
	}
	var out []string
	if !c.SecureCookies {
		out = append(out, "COOKIE_SECURE is off in production; session cookies will be sent over plain HTTP")
	}
	if c.ViewSaltGenerated {
		out = append(out, "VIEW_SALT is unset in production; a random per-process salt breaks view deduplication across restarts and replicas")
	}
	if strings.Contains(c.AllowedOrigin, "localhost") || strings.Contains(c.AllowedOrigin, "127.0.0.1") {
		out = append(out, "ALLOWED_ORIGIN still points at localhost in production; browser requests from the real frontend origin will be blocked by CORS")
	}
	if c.MigrationDatabaseURL == "" {
		out = append(out, "MIGRATION_DATABASE_URL is unset in production; the application is connecting with whatever rights DATABASE_URL grants, so a compromise can alter or drop the schema")
	}
	return out
}

func (c Config) MigrationURL() string {
	if c.MigrationDatabaseURL != "" {
		return c.MigrationDatabaseURL
	}
	return c.DatabaseURL
}

func (c Config) SeparateMigrationRole() bool {
	return c.MigrationDatabaseURL != "" && c.MigrationDatabaseURL != c.DatabaseURL
}

func randomSalt() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "commissary"
	}
	return hex.EncodeToString(b[:])
}
