package config

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"
	"golang.org/x/crypto/bcrypt"
)

// Config contains the complete runtime configuration for the blog server.
type Config struct {
	Addr              string
	GinMode           string
	DatabaseURL       string
	AdminPasswordHash []byte
	JWTSecret         []byte
	SiteURL           *url.URL
	PostsDir          string
	DraftsDir         string
	UploadsDir        string
	AssetsDir         string
	TemplateFile      string
}

// Load reads an optional dotenv file, then validates the effective environment.
// Values already present in the process environment take precedence over .env.
func Load() (*Config, error) {
	if err := loadDotEnv(); err != nil {
		return nil, err
	}

	passwordHash, err := loadPasswordHash()
	if err != nil {
		return nil, err
	}
	jwtSecretValue := os.Getenv("JWT_SECRET")
	if jwtSecretValue == "" {
		// Keep existing deployments working while they move from the old name.
		jwtSecretValue = os.Getenv("SESSION_KEY")
	}
	jwtSecret := []byte(jwtSecretValue)
	if len(jwtSecret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET must contain at least 32 bytes")
	}

	siteURLValue := strings.TrimRight(envOr("SITE_URL", "http://localhost:8080"), "/")
	siteURL, err := url.Parse(siteURLValue)
	if err != nil || siteURL.Scheme == "" || siteURL.Host == "" {
		return nil, fmt.Errorf("SITE_URL must be an absolute URL: %q", siteURLValue)
	}

	ginMode := envOr("GIN_MODE", "release")
	switch ginMode {
	case "debug", "release", "test":
	default:
		return nil, fmt.Errorf("GIN_MODE must be debug, release, or test")
	}

	return &Config{
		Addr:              envOr("ADDR", ":8080"),
		GinMode:           ginMode,
		DatabaseURL:       os.Getenv("DATABASE_URL"),
		AdminPasswordHash: passwordHash,
		JWTSecret:         jwtSecret,
		SiteURL:           siteURL,
		PostsDir:          pathOrParent("POSTS_DIR", "entradas"),
		DraftsDir:         pathOrParent("DRAFTS_DIR", "drafts"),
		UploadsDir:        pathOrParent("UPLOADS_DIR", "uploads"),
		AssetsDir:         pathOrParent("ASSETS_DIR", "frontend/assets"),
		TemplateFile:      pathOrParent("TEMPLATE_FILE", "frontend/templates/pages.html"),
	}, nil
}

func loadDotEnv() error {
	if path := os.Getenv("ENV_FILE"); path != "" {
		if err := godotenv.Load(path); err != nil {
			return fmt.Errorf("load ENV_FILE %q: %w", path, err)
		}
		return nil
	}

	for _, candidate := range []string{".env", filepath.Join("..", ".env")} {
		if _, err := os.Stat(candidate); err == nil {
			if err := godotenv.Load(candidate); err != nil {
				return fmt.Errorf("load dotenv file %q: %w", candidate, err)
			}
			return nil
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect dotenv file %q: %w", candidate, err)
		}
	}
	return nil
}

func loadPasswordHash() ([]byte, error) {
	if encoded := os.Getenv("ADMIN_PASSWORD_HASH_B64"); encoded != "" {
		hash, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("ADMIN_PASSWORD_HASH_B64 must be a base64-encoded bcrypt hash: %w", err)
		}
		if _, err := bcrypt.Cost(hash); err != nil {
			return nil, fmt.Errorf("ADMIN_PASSWORD_HASH_B64 does not contain a valid bcrypt hash: %w", err)
		}
		return hash, nil
	}

	// Raw bcrypt hashes remain supported for environments that inject secrets directly.
	if raw := os.Getenv("ADMIN_PASSWORD_HASH"); raw != "" {
		if _, err := bcrypt.Cost([]byte(raw)); err != nil {
			return nil, fmt.Errorf("ADMIN_PASSWORD_HASH is not a valid bcrypt hash: %w", err)
		}
		return []byte(raw), nil
	}

	if password := os.Getenv("ADMIN_PASSWORD"); password != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return nil, fmt.Errorf("hash ADMIN_PASSWORD: %w", err)
		}
		return hash, nil
	}

	return nil, fmt.Errorf("set ADMIN_PASSWORD or ADMIN_PASSWORD_HASH_B64")
}

func pathOrParent(key, defaultPath string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	if _, err := os.Stat(defaultPath); err == nil {
		return defaultPath
	}
	parent := filepath.Join("..", defaultPath)
	if _, err := os.Stat(parent); err == nil {
		return parent
	}
	return defaultPath
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
