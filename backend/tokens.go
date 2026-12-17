package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	accessTokenIssuer    = "mi-blog"
	accessTokenAudience  = "mi-blog-api"
	accessTokenLifetime  = 15 * time.Minute
	refreshTokenLifetime = 30 * 24 * time.Hour
	refreshCookieName    = "blog_refresh"
)

var (
	errRefreshInvalid = errors.New("refresh token is invalid")
	errRefreshExpired = errors.New("refresh token has expired")
	errRefreshReplay  = errors.New("refresh token reuse detected")
)

type refreshSession struct {
	TokenHash  string    `gorm:"primaryKey;size:64"`
	FamilyID   string    `gorm:"not null;index:refresh_sessions_family_idx"`
	KeyVersion string    `gorm:"not null;size:64"`
	ExpiresAt  time.Time `gorm:"not null;index"`
	CreatedAt  time.Time `gorm:"not null"`
	RevokedAt  *time.Time
	ReplacedBy string `gorm:"size:64"`
}

type accessTokenClaims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

type accessTokenRequest struct {
	Password string `json:"password"`
}

type accessTokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

func deriveAccessTokenKey(secret []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte("mi-blog/admin-bearer-signing-key/v1"))
	return mac.Sum(nil)
}

func (a *app) passwordMatches(password string) bool {
	if err := bcrypt.CompareHashAndPassword(a.passwordHash, []byte(password)); err != nil {
		time.Sleep(300 * time.Millisecond)
		return false
	}
	return true
}

func (a *app) PostAuthToken(c *gin.Context) {
	if !a.loginLimiter.Allow() {
		c.Header("Retry-After", "8")
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "Demasiados intentos. Espera un minuto."})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
	var input accessTokenRequest
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "solicitud JSON no válida"})
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "solicitud JSON no válida"})
		return
	}
	if !a.passwordMatches(input.Password) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "credenciales no válidas"})
		return
	}
	if a.db == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "PostgreSQL es necesario para mantener la sesión"})
		return
	}

	token, err := a.newAccessToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo crear el token"})
		return
	}
	refreshToken, expiresAt, err := a.createRefreshSession(c.Request)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo crear la sesión"})
		return
	}
	a.setRefreshCookie(c.Writer, refreshToken, expiresAt)
	c.JSON(http.StatusOK, accessTokenResponse{
		AccessToken: token,
		TokenType:   "Bearer",
		ExpiresIn:   int64(accessTokenLifetime.Seconds()),
	})
}

func (a *app) PostAuthRefresh(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	if !a.sameOrigin(c.Request) {
		c.JSON(http.StatusForbidden, gin.H{"error": "origen no permitido"})
		return
	}
	if !a.loginLimiter.Allow() {
		c.Header("Retry-After", "8")
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "demasiadas solicitudes de renovación"})
		return
	}
	if a.db == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "PostgreSQL no está disponible"})
		return
	}
	refreshToken, err := c.Cookie(refreshCookieName)
	if err != nil || refreshToken == "" {
		a.clearRefreshCookie(c.Writer)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "sesión caducada"})
		return
	}
	accessToken, err := a.newAccessToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo crear el token"})
		return
	}
	rotatedToken, expiresAt, err := a.rotateRefreshToken(c.Request, refreshToken)
	if err != nil {
		if errors.Is(err, errRefreshInvalid) || errors.Is(err, errRefreshExpired) || errors.Is(err, errRefreshReplay) {
			a.clearRefreshCookie(c.Writer)
			c.JSON(http.StatusUnauthorized, gin.H{"error": "sesión caducada; vuelve a entrar"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo renovar la sesión"})
		return
	}
	a.setRefreshCookie(c.Writer, rotatedToken, expiresAt)
	c.JSON(http.StatusOK, accessTokenResponse{
		AccessToken: accessToken,
		TokenType:   "Bearer",
		ExpiresIn:   int64(accessTokenLifetime.Seconds()),
	})
}

func (a *app) PostAuthLogout(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if !a.sameOrigin(c.Request) {
		c.JSON(http.StatusForbidden, gin.H{"error": "origen no permitido"})
		return
	}
	defer a.clearRefreshCookie(c.Writer)
	refreshToken, err := c.Cookie(refreshCookieName)
	if err != nil || refreshToken == "" {
		c.Status(http.StatusNoContent)
		return
	}
	if a.db == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "PostgreSQL no está disponible"})
		return
	}
	var session refreshSession
	if err := a.db.WithContext(c.Request.Context()).Where("token_hash = ?", hashRefreshToken(refreshToken)).First(&session).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.Status(http.StatusNoContent)
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo cerrar la sesión"})
		return
	}
	if err := a.db.WithContext(c.Request.Context()).Model(&refreshSession{}).
		Where("family_id = ? AND revoked_at IS NULL", session.FamilyID).
		Update("revoked_at", time.Now().UTC()).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "no se pudo cerrar la sesión"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *app) createRefreshSession(r *http.Request) (string, time.Time, error) {
	refreshToken, err := randomToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	familyID, err := randomToken(24)
	if err != nil {
		return "", time.Time{}, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(refreshTokenLifetime)
	session := refreshSession{
		TokenHash:  hashRefreshToken(refreshToken),
		FamilyID:   familyID,
		KeyVersion: a.keyVersion(),
		ExpiresAt:  expiresAt,
		CreatedAt:  now,
	}
	err = a.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at <= ?", now).Delete(&refreshSession{}).Error; err != nil {
			return err
		}
		return tx.Create(&session).Error
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return refreshToken, expiresAt, nil
}

func (a *app) rotateRefreshToken(r *http.Request, oldToken string) (string, time.Time, error) {
	newToken, err := randomToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	oldHash, newHash := hashRefreshToken(oldToken), hashRefreshToken(newToken)
	now := time.Now().UTC()
	var expiresAt time.Time
	var authErr error
	err = a.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		var current refreshSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("token_hash = ?", oldHash).First(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				authErr = errRefreshInvalid
				return nil
			}
			return err
		}
		if current.RevokedAt != nil {
			authErr = errRefreshReplay
			return tx.Model(&refreshSession{}).Where("family_id = ? AND revoked_at IS NULL", current.FamilyID).Update("revoked_at", now).Error
		}
		if current.KeyVersion != a.keyVersion() {
			authErr = errRefreshInvalid
			return tx.Model(&refreshSession{}).Where("family_id = ? AND revoked_at IS NULL", current.FamilyID).Update("revoked_at", now).Error
		}
		if !current.ExpiresAt.After(now) {
			authErr = errRefreshExpired
			return tx.Model(&refreshSession{}).Where("family_id = ? AND revoked_at IS NULL", current.FamilyID).Update("revoked_at", now).Error
		}
		current.RevokedAt = &now
		current.ReplacedBy = newHash
		if err := tx.Save(&current).Error; err != nil {
			return err
		}
		expiresAt = current.ExpiresAt
		return tx.Create(&refreshSession{
			TokenHash:  newHash,
			FamilyID:   current.FamilyID,
			KeyVersion: a.keyVersion(),
			ExpiresAt:  expiresAt,
			CreatedAt:  now,
		}).Error
	})
	if err != nil {
		return "", time.Time{}, err
	}
	if authErr != nil {
		return "", time.Time{}, authErr
	}
	return newToken, expiresAt, nil
}

func hashRefreshToken(token string) string {
	digest := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", digest[:])
}

func (a *app) keyVersion() string {
	digest := sha256.Sum256(a.jwtKey)
	return fmt.Sprintf("%x", digest[:])
}

func (a *app) setRefreshCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	maxAge := int(time.Until(expiresAt).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name: refreshCookieName, Value: token, Path: "/api/auth", HttpOnly: true,
		Secure: a.siteURL.Scheme == "https", SameSite: http.SameSiteStrictMode,
		Expires: expiresAt, MaxAge: maxAge,
	})
}

func (a *app) clearRefreshCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: refreshCookieName, Value: "", Path: "/api/auth", HttpOnly: true,
		Secure: a.siteURL.Scheme == "https", SameSite: http.SameSiteStrictMode,
		Expires: time.Unix(1, 0), MaxAge: -1,
	})
}

func (a *app) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return false
	}
	return strings.EqualFold(parsed.Scheme, a.siteURL.Scheme) && strings.EqualFold(parsed.Host, r.Host)
}

func (a *app) newAccessToken() (string, error) {
	now := time.Now()
	claims := accessTokenClaims{
		Role: "admin",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    accessTokenIssuer,
			Subject:   "admin",
			Audience:  []string{accessTokenAudience},
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(accessTokenLifetime)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString(a.jwtKey)
}

func (a *app) validAccessToken(value string) bool {
	claims := &accessTokenClaims{}
	token, err := jwt.ParseWithClaims(value, claims, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected JWT signing method")
		}
		return a.jwtKey, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(accessTokenIssuer),
		jwt.WithAudience(accessTokenAudience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || token == nil || !token.Valid {
		return false
	}
	return claims.Subject == "admin" && claims.Role == "admin"
}

func (a *app) bearerTokenStatus(r *http.Request) (present, valid bool) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return false, false
	}
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return true, false
	}
	return true, a.validAccessToken(parts[1])
}
