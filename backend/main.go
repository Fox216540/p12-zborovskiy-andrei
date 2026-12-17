package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"blog/api"
	"blog/config"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type app struct {
	db           *gorm.DB
	pages        *template.Template
	passwordHash []byte
	jwtKey       []byte
	loginLimiter *rate.Limiter
	siteURL      *url.URL
	postsDir     string
	draftsDir    string
	uploadsDir   string
	assetsDir    string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	handled, err := runCommand(args)
	if handled || err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	gin.SetMode(cfg.GinMode)
	a, err := newApp(cfg)
	if err != nil {
		return err
	}

	server := &http.Server{Addr: cfg.Addr, Handler: a.routes(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("blog listening on %s", cfg.Addr)
	return server.ListenAndServe()
}

func runCommand(args []string) (bool, error) {
	if len(args) == 0 {
		return false, nil
	}

	switch args[0] {
	case "healthcheck":
		return true, runHealthcheck()
	case "hash-password":
		return true, hashPassword(args[1:])
	default:
		return false, nil
	}
}

func runHealthcheck() error {
	response, err := http.Get("http://127.0.0.1:8080/healthz")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("health endpoint returned %s", response.Status)
	}
	return nil
}

func hashPassword(args []string) error {
	if len(args) != 1 || args[0] == "" {
		return fmt.Errorf("usage: go run ./backend hash-password 'your password'")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(args[0]), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = fmt.Println(base64.StdEncoding.EncodeToString(hash))
	return err
}

func newApp(cfg *config.Config) (*app, error) {
	if err := os.MkdirAll(cfg.PostsDir, 0755); err != nil {
		return nil, fmt.Errorf("create posts directory: %w", err)
	}
	if err := os.MkdirAll(cfg.DraftsDir, 0755); err != nil {
		return nil, fmt.Errorf("create drafts directory: %w", err)
	}
	if err := os.MkdirAll(cfg.UploadsDir, 0755); err != nil {
		return nil, fmt.Errorf("create uploads directory: %w", err)
	}
	pages, err := loadPages(cfg.TemplateFile)
	if err != nil {
		return nil, fmt.Errorf("load frontend template %s: %w", cfg.TemplateFile, err)
	}

	a := &app{
		pages:        pages,
		passwordHash: cfg.AdminPasswordHash,
		jwtKey:       deriveAccessTokenKey(cfg.JWTSecret),
		loginLimiter: rate.NewLimiter(rate.Every(time.Minute/8), 8),
		siteURL:      cfg.SiteURL,
		postsDir:     cfg.PostsDir,
		draftsDir:    cfg.DraftsDir,
		uploadsDir:   cfg.UploadsDir,
		assetsDir:    cfg.AssetsDir,
	}
	db, err := openDatabase(cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	a.db = db
	return a, nil
}

func openDatabase(databaseURL string) (*gorm.DB, error) {
	if databaseURL == "" {
		log.Println("DATABASE_URL is unset; comment features will return service unavailable")
		return nil, nil
	}

	db, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get PostgreSQL connection: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	if err := db.WithContext(ctx).AutoMigrate(&comment{}, &refreshSession{}); err != nil {
		return nil, fmt.Errorf("migrate PostgreSQL schema: %w", err)
	}
	return db, nil
}

func (a *app) routes() *gin.Engine {
	router := gin.New()
	_ = router.SetTrustedProxies(nil)
	router.Use(gin.Logger(), gin.Recovery(), func(c *gin.Context) {
		header := c.Writer.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Content-Security-Policy", "default-src 'self'; base-uri 'self'; object-src 'none'; form-action 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; font-src 'self' data:")
		if strings.HasPrefix(c.Request.URL.Path, "/admin") || strings.HasPrefix(c.Request.URL.Path, "/api/auth/") {
			header.Set("Cache-Control", "no-store")
		}
		if c.Request.URL.Path == "/api/admin" || strings.HasPrefix(c.Request.URL.Path, "/api/admin/") {
			header.Set("Cache-Control", "no-store")
			if hasToken, valid := a.bearerTokenStatus(c.Request); !hasToken || !valid {
				c.Header("WWW-Authenticate", `Bearer realm="mi-blog-admin"`)
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Autenticación requerida"})
				return
			}
		}
		c.Next()
	})
	api.RegisterHandlers(router, a)
	return router
}

func methodNotAllowed(w http.ResponseWriter) {
	http.Error(w, "Método no permitido", http.StatusMethodNotAllowed)
}

func (a *app) serveAsset(w http.ResponseWriter, r *http.Request, filename string) {
	if !assetNamePattern.MatchString(filename) || filepath.Base(filename) != filename {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(a.assetsDir, filename))
}

var assetNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+\.(css|js)$`)

var postNamePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}-[a-z0-9-]+\.html$`)

func validPostName(name string) bool { return postNamePattern.MatchString(name) }

func (a *app) postPath(name string) string { return filepath.Join(a.postsDir, name) }

func randomToken(size int) (string, error) {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func (a *app) serveUpload(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/uploads/")
	if name == "" || filepath.Base(name) != name || strings.Contains(name, "..") {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, filepath.Join(a.uploadsDir, name))
}

func (a *app) uploadImage(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20)
	if err := r.ParseMultipartForm(6 << 20); err != nil {
		http.Error(w, "La imagen supera el límite de 5 MB", http.StatusRequestEntityTooLarge)
		return
	}
	file, _, err := r.FormFile("image")
	if err != nil {
		http.Error(w, "Falta la imagen", http.StatusBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 5<<20+1))
	if err != nil || len(data) > 5<<20 {
		http.Error(w, "La imagen supera el límite de 5 MB", http.StatusRequestEntityTooLarge)
		return
	}
	contentType := http.DetectContentType(data)
	extensions := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp"}
	ext, ok := extensions[contentType]
	if !ok {
		http.Error(w, "Formato no admitido (usa JPG, PNG, GIF o WebP)", http.StatusUnsupportedMediaType)
		return
	}
	token, err := randomToken(18)
	if err != nil {
		http.Error(w, "No se pudo guardar la imagen", http.StatusInternalServerError)
		return
	}
	name := token + ext
	if err := os.WriteFile(filepath.Join(a.uploadsDir, name), data, 0644); err != nil {
		http.Error(w, "No se pudo guardar la imagen", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"url": "/uploads/" + name})
}

func (a *app) databaseAvailable(w http.ResponseWriter) bool {
	if a.db == nil {
		http.Error(w, "Los comentarios requieren configurar DATABASE_URL", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func plainText(value string) string {
	value = html.UnescapeString(tagPattern.ReplaceAllString(value, " "))
	return strings.Join(strings.Fields(value), " ")
}

func feedURL(base *url.URL, path string) string {
	copyURL := *base
	copyURL.Path = strings.TrimRight(copyURL.Path, "/") + path
	copyURL.RawQuery, copyURL.Fragment = "", ""
	return copyURL.String()
}
