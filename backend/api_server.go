package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type adminPostSummary struct {
	Filename  string `json:"filename"`
	Title     string `json:"title"`
	Date      string `json:"date"`
	DateLabel string `json:"date_label"`
	URL       string `json:"url"`
	Summary   string `json:"summary"`
}

type adminPostResponse struct {
	adminPostSummary
	Content string `json:"content"`
}

type adminDraftSummary struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Date         string    `json:"date"`
	UpdatedAt    time.Time `json:"updated_at"`
	PostFilename string    `json:"post_filename,omitempty"`
}

type adminDraftResponse struct {
	adminDraftSummary
	Content string `json:"content"`
}

type adminCommentResponse struct {
	ID           int64     `json:"id"`
	PostFilename string    `json:"post_filename"`
	PostTitle    string    `json:"post_title"`
	Author       string    `json:"author"`
	Body         string    `json:"body"`
	CreatedAt    time.Time `json:"created_at"`
}

type adminDashboardResponse struct {
	Posts         []adminPostSummary     `json:"posts"`
	Drafts        []adminDraftSummary    `json:"drafts"`
	Comments      []adminCommentResponse `json:"comments"`
	CommentsError string                 `json:"comments_error,omitempty"`
}

type createDraftRequest struct {
	PostFilename string `json:"post_filename"`
}

type saveDraftRequest struct {
	Title   string `json:"title"`
	Date    string `json:"date"`
	Content string `json:"content"`
}

type previewRequest struct {
	Title   string `json:"title"`
	Date    string `json:"date"`
	Content string `json:"content"`
}

type previewResponse struct {
	Title   string `json:"title"`
	Date    string `json:"date"`
	Content string `json:"content"`
}

func (a *app) GetHome(c *gin.Context) { a.home(c.Writer, c.Request) }
func (a *app) GetRSS(c *gin.Context)  { a.rss(c.Writer, c.Request) }
func (a *app) GetAtom(c *gin.Context) { a.atom(c.Writer, c.Request) }

func (a *app) GetHealth(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (a *app) renderAdminShell(c *gin.Context) {
	a.render(c.Writer, "admin-shell", map[string]string{"PageTitle": "Administración"})
}

func (a *app) GetAdmin(c *gin.Context)      { a.renderAdminShell(c) }
func (a *app) GetAdminLogin(c *gin.Context) { a.renderAdminShell(c) }
func (a *app) GetNewPost(c *gin.Context)    { a.renderAdminShell(c) }
func (a *app) GetAdminDraftShell(c *gin.Context, draftID string) {
	_ = draftID
	a.renderAdminShell(c)
}
func (a *app) GetEditPost(c *gin.Context, filename string) {
	_ = filename
	a.renderAdminShell(c)
}

func (a *app) GetAdminDashboard(c *gin.Context) {
	posts, err := a.allPosts()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudieron cargar los artículos"})
		return
	}
	response := adminDashboardResponse{
		Posts:    make([]adminPostSummary, 0, len(posts)),
		Drafts:   make([]adminDraftSummary, 0),
		Comments: make([]adminCommentResponse, 0),
	}
	for _, value := range posts {
		response.Posts = append(response.Posts, summarizePost(value))
	}
	drafts, err := a.allDrafts()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudieron cargar los borradores"})
		return
	}
	for _, value := range drafts {
		response.Drafts = append(response.Drafts, summarizeDraft(value))
	}

	if a.db == nil {
		response.CommentsError = "Configura DATABASE_URL para activar los comentarios."
		c.JSON(http.StatusOK, response)
		return
	}
	var comments []comment
	if err := a.db.WithContext(c.Request.Context()).Order("created_at DESC").Limit(500).Find(&comments).Error; err != nil {
		response.CommentsError = "No se pudieron cargar los comentarios."
		c.JSON(http.StatusOK, response)
		return
	}
	titles := make(map[string]string, len(posts))
	for _, value := range posts {
		titles[value.Filename] = value.Title
	}
	for _, value := range comments {
		title := titles[value.PostFilename]
		if title == "" {
			title = value.PostFilename
		}
		response.Comments = append(response.Comments, adminCommentResponse{
			ID: value.ID, PostFilename: value.PostFilename, PostTitle: title,
			Author: value.Author, Body: value.Body, CreatedAt: value.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, response)
}

func (a *app) GetAdminPost(c *gin.Context, filename string) {
	value, err := a.readPost(filename)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Artículo no encontrado"})
		return
	}
	c.JSON(http.StatusOK, adminPostResponse{adminPostSummary: summarizePost(value), Content: string(value.Body)})
}

func (a *app) PostAdminDraft(c *gin.Context) {
	var input createDraftRequest
	if !decodeAdminJSON(c, 4<<10, &input) {
		return
	}
	draft, err := a.createDraft(input.PostFilename)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Artículo no encontrado"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo crear el borrador"})
		return
	}
	status := http.StatusCreated
	if input.PostFilename != "" {
		status = http.StatusOK
	}
	c.JSON(status, summarizeDraftFull(draft))
}

func (a *app) GetAdminDraft(c *gin.Context, id string) {
	draft, err := a.readDraft(id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Borrador no encontrado"})
		return
	}
	c.JSON(http.StatusOK, summarizeDraftFull(draft))
}

func (a *app) PutAdminDraft(c *gin.Context, id string) {
	var input saveDraftRequest
	if !decodeAdminJSON(c, (1<<20)+(32<<10), &input) {
		return
	}
	draft, err := a.updateDraft(id, input.Title, input.Date, input.Content)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Borrador no encontrado"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, summarizeDraftFull(draft))
}

func (a *app) DeleteAdminDraft(c *gin.Context, id string) {
	if err := a.deleteDraft(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Borrador no encontrado"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo eliminar el borrador"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *app) PostPublishAdminDraft(c *gin.Context, id string) {
	value, err := a.publishDraft(id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Borrador no encontrado"})
			return
		}
		var validationErr *draftValidationError
		if errors.As(err, &validationErr) {
			c.JSON(http.StatusBadRequest, gin.H{"error": validationErr.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo publicar el artículo"})
		return
	}
	c.JSON(http.StatusOK, summarizePost(value))
}

func (a *app) PostAdminPreview(c *gin.Context) {
	var input previewRequest
	if !decodeAdminJSON(c, (1<<20)+(32<<10), &input) {
		return
	}
	input.Title = strings.TrimSpace(input.Title)
	if len([]rune(input.Title)) > 150 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "El título debe tener como máximo 150 caracteres."})
		return
	}
	if len(input.Content) > 1<<20 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "El artículo supera el límite de 1 MB."})
		return
	}
	clean := sanitizeArticleHTML(input.Content)
	if input.Title == "" {
		input.Title = "Sin título"
	}
	c.JSON(http.StatusOK, previewResponse{Title: input.Title, Date: input.Date, Content: clean})
}

func (a *app) PostAdminUpload(c *gin.Context) { a.uploadImage(c.Writer, c.Request) }

func (a *app) DeleteAdminComment(c *gin.Context, id int64) {
	if id < 1 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comentario no encontrado"})
		return
	}
	if !a.databaseAvailable(c.Writer) {
		return
	}
	result := a.db.WithContext(c.Request.Context()).Where("id = ?", id).Delete(&comment{})
	if result.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "No se pudo eliminar el comentario"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Comentario no encontrado"})
		return
	}
	c.Status(http.StatusNoContent)
}

func (a *app) PostComment(c *gin.Context, filename string) {
	_ = filename
	a.addComment(c.Writer, c.Request)
}

func (a *app) GetUpload(c *gin.Context, filename string) {
	_ = filename
	a.serveUpload(c.Writer, c.Request)
}

func (a *app) GetAsset(c *gin.Context, filename string) {
	a.serveAsset(c.Writer, c.Request, filename)
}

func (a *app) GetArticle(c *gin.Context, filename string) {
	_ = filename
	a.article(c.Writer, c.Request)
}

func summarizePost(value post) adminPostSummary {
	return adminPostSummary{
		Filename: value.Filename, Title: value.Title, Date: value.Date.Format("2006-01-02"),
		DateLabel: value.DateText, URL: value.URL, Summary: value.Summary,
	}
}

func summarizeDraft(value postDraft) adminDraftSummary {
	return adminDraftSummary{ID: value.ID, Title: value.Title, Date: value.Date, UpdatedAt: value.UpdatedAt, PostFilename: value.PostFile}
}

func summarizeDraftFull(value postDraft) adminDraftResponse {
	return adminDraftResponse{adminDraftSummary: summarizeDraft(value), Content: value.Content}
}

func decodeAdminJSON(c *gin.Context, maxBytes int64, destination any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Solicitud JSON no válida"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Solicitud JSON no válida"})
		return false
	}
	return true
}
