package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

type Env string

const (
	EnvDevelopment Env = "development"
	EnvProduction  Env = "production"
)

const (
	EnvVar      = "APP_ENV"
	EnvFileVar  = "ENV_FILE"
	DefaultFile = ".env"
)

func ParseEnv(raw string) Env {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "production", "prod":
		return EnvProduction
	default:
		return EnvDevelopment
	}
}

func CurrentEnv() Env { return ParseEnv(os.Getenv(EnvVar)) }

type LoadResult struct {
	Path    string
	Found   bool
	Loaded  int
	Skipped int
}

func LoadDotenv() (LoadResult, error) {
	path := DefaultFile
	if override := strings.TrimSpace(os.Getenv(EnvFileVar)); override != "" {
		path = override
	}
	res := LoadResult{Path: path}

	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	defer f.Close()
	res.Found = true

	values, err := parseDotenv(f)
	if err != nil {
		return res, fmt.Errorf("%s: %w", path, err)
	}
	for key, value := range values {
		if _, present := os.LookupEnv(key); present {
			res.Skipped++
			continue
		}
		if err := os.Setenv(key, value); err != nil {
			return res, fmt.Errorf("%s: %w", path, err)
		}
		res.Loaded++
	}
	return res, nil
}

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

func parseDotenv(r io.Reader) (map[string]string, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return godotenv.Parse(bytes.NewReader(bytes.TrimPrefix(raw, utf8BOM)))
}
