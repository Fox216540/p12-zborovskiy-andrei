package main

import (
	"fmt"
	"html"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/microcosm-cc/bluemonday"
)

type post struct {
	Filename string
	Title    string
	Date     time.Time
	DateText string
	URL      string
	Summary  string
	Body     template.HTML
}

type comment struct {
	ID           int64     `gorm:"primaryKey"`
	PostFilename string    `gorm:"not null;index:comments_post_created_idx,priority:1"`
	PostTitle    string    `gorm:"-"`
	Author       string    `gorm:"not null"`
	Body         string    `gorm:"not null"`
	CreatedAt    time.Time `gorm:"not null;index:comments_post_created_idx,priority:2"`
}

type homeData struct {
	PageTitle string
	Posts     []post
}

type articleData struct {
	PageTitle string
	Post      post
	Comments  []comment
	DBError   string
}

var (
	headingPattern     = regexp.MustCompile(`(?is)<h1\b[^>]*>(.*?)</h1\s*>`)
	tagPattern         = regexp.MustCompile(`(?s)<[^>]*>`)
	imageTagPattern    = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	imageSourcePattern = regexp.MustCompile(`(?i)\bsrc\s*=\s*["']?([^"'\s>]+)`)
	localImagePattern  = regexp.MustCompile(`^/uploads/[A-Za-z0-9_-]+\.(jpg|png|gif|webp)$`)
	contentPolicy      = func() *bluemonday.Policy {
		policy := bluemonday.UGCPolicy()
		policy.AllowRelativeURLs(true)
		policy.AllowURLSchemes("http", "https", "mailto")
		policy.AllowAttrs("src", "alt", "title", "width", "height").OnElements("img")
		policy.AllowAttrs("class").Matching(regexp.MustCompile(`^[a-zA-Z0-9 _-]{1,80}$`)).OnElements("p", "img", "h2", "h3")
		return policy
	}()
)

func (a *app) allPosts() ([]post, error) {
	entries, err := os.ReadDir(a.postsDir)
	if err != nil {
		return nil, err
	}
	posts := make([]post, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !validPostName(entry.Name()) {
			continue
		}
		p, err := a.readPost(entry.Name())
		if err != nil {
			continue
		}
		posts = append(posts, p)
	}
	sort.Slice(posts, func(i, j int) bool {
		if posts[i].Date.Equal(posts[j].Date) {
			return posts[i].Filename > posts[j].Filename
		}
		return posts[i].Date.After(posts[j].Date)
	})
	return posts, nil
}

func titleFromFilename(filename string) string {
	stem := strings.TrimSuffix(filename, ".html")
	if len(stem) > 11 {
		stem = stem[11:]
	}
	words := strings.Fields(strings.ReplaceAll(stem, "-", " "))
	for i, word := range words {
		if word != "" {
			words[i] = strings.ToUpper(word[:1]) + word[1:]
		}
	}
	if len(words) == 0 {
		return "Artículo"
	}
	return strings.Join(words, " ")
}

func (a *app) readPost(filename string) (post, error) {
	if !validPostName(filename) {
		return post{}, os.ErrNotExist
	}
	data, err := os.ReadFile(a.postPath(filename))
	if err != nil {
		return post{}, err
	}
	safeHTML := sanitizeArticleHTML(string(data))
	title := titleFromFilename(filename)
	body := safeHTML
	if match := headingPattern.FindStringSubmatch(safeHTML); len(match) == 2 {
		parsedTitle := plainText(match[1])
		if parsedTitle != "" {
			title = parsedTitle
		}
		body = headingPattern.ReplaceAllString(safeHTML, "")
	}
	date, err := time.Parse("2006-01-02", filename[:10])
	if err != nil {
		return post{}, err
	}
	text := plainText(body)
	runes := []rune(text)
	if len(runes) > 220 {
		text = string(runes[:220]) + "…"
	}
	return post{
		Filename: filename,
		Title:    title,
		Date:     date,
		DateText: date.Format("02 Jan 2006"),
		URL:      "/entradas/" + filename,
		Summary:  text,
		Body:     template.HTML(body),
	}, nil
}

func (a *app) home(w http.ResponseWriter, r *http.Request) {
	posts, err := a.allPosts()
	if err != nil {
		http.Error(w, "No se pudieron cargar los artículos", http.StatusInternalServerError)
		return
	}
	a.render(w, "home", homeData{PageTitle: "Blog de Andrei", Posts: posts})
}

func (a *app) article(w http.ResponseWriter, r *http.Request) {
	filename := strings.TrimPrefix(r.URL.Path, "/entradas/")
	if strings.Contains(filename, "/") || !validPostName(filename) {
		http.NotFound(w, r)
		return
	}
	p, err := a.readPost(filename)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	data := articleData{PageTitle: p.Title, Post: p}
	if a.db != nil {
		if err := a.db.WithContext(r.Context()).Where("post_filename = ?", filename).Order("created_at ASC").Find(&data.Comments).Error; err != nil {
			data.DBError = "Los comentarios no están disponibles en este momento."
		}
	} else {
		data.DBError = "Los comentarios requieren configurar el servidor de base de datos."
	}
	a.render(w, "article", data)
}

func (a *app) addComment(w http.ResponseWriter, r *http.Request) {
	if !a.databaseAvailable(w) {
		return
	}
	filename := strings.TrimPrefix(r.URL.Path, "/comments/")
	if strings.Contains(filename, "/") || !validPostName(filename) {
		http.NotFound(w, r)
		return
	}
	if _, err := a.readPost(filename); err != nil {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Formulario demasiado grande", http.StatusRequestEntityTooLarge)
		return
	}
	author := strings.TrimSpace(r.FormValue("author"))
	body := strings.TrimSpace(r.FormValue("body"))
	if len([]rune(author)) < 1 || len([]rune(author)) > 80 || len([]rune(body)) < 1 || len([]rune(body)) > 3000 {
		http.Error(w, "El nombre debe tener hasta 80 caracteres y el comentario hasta 3000", http.StatusBadRequest)
		return
	}
	entry := comment{PostFilename: filename, Author: author, Body: body}
	if err := a.db.WithContext(r.Context()).Create(&entry).Error; err != nil {
		http.Error(w, "No se pudo guardar el comentario", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/entradas/"+filename+"#comentarios", http.StatusSeeOther)
}

func validatePostTitleAndBody(title, body string) error {
	if len([]rune(title)) < 1 || len([]rune(title)) > 150 {
		return fmt.Errorf("El título debe tener entre 1 y 150 caracteres.")
	}
	if len(body) > 1<<20 {
		return fmt.Errorf("El artículo supera el límite de 1 MB.")
	}
	if strings.TrimSpace(plainText(body)) == "" {
		return fmt.Errorf("Escribe el contenido del artículo.")
	}
	return nil
}

func validatePostInput(title, body string) (string, error) {
	if err := validatePostTitleAndBody(title, body); err != nil {
		return "", err
	}
	clean := sanitizeArticleHTML(body)
	if strings.TrimSpace(plainText(clean)) == "" && !strings.Contains(clean, "<img") {
		return "", fmt.Errorf("El artículo no contiene texto o imágenes admitidos.")
	}
	return clean, nil
}

func sanitizeArticleHTML(value string) string {
	safe := contentPolicy.Sanitize(value)
	return imageTagPattern.ReplaceAllStringFunc(safe, func(tag string) string {
		match := imageSourcePattern.FindStringSubmatch(tag)
		if len(match) != 2 || !localImagePattern.MatchString(match[1]) {
			return ""
		}
		return tag
	})
}

func slugify(title string) string {
	var builder strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(title) {
		if unicode.IsLetter(r) && r <= unicode.MaxASCII || unicode.IsDigit(r) && r <= unicode.MaxASCII {
			builder.WriteRune(r)
			lastDash = false
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		} else if !lastDash && builder.Len() > 0 {
			builder.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(builder.String(), "-")
}

func (a *app) createPostFile(date, title, body string) (string, error) {
	base := date + "-" + slugify(title)
	if strings.HasSuffix(base, "-") || base == date+"-" {
		base += "articulo"
	}
	for suffix := 1; ; suffix++ {
		name := base + ".html"
		if suffix > 1 {
			name = fmt.Sprintf("%s-%d.html", base, suffix)
		}
		if !validPostName(name) {
			return "", fmt.Errorf("nombre de artículo no válido")
		}
		if _, err := os.Stat(a.postPath(name)); errorsIsNotExist(err) {
			if err := a.savePost(name, title, body); err != nil {
				return "", err
			}
			return name, nil
		} else if err != nil {
			return "", err
		}
	}
}

func errorsIsNotExist(err error) bool { return err != nil && os.IsNotExist(err) }

func (a *app) savePost(filename, title, body string) error {
	if !validPostName(filename) {
		return fmt.Errorf("nombre de artículo no válido")
	}
	data := "<h1>" + html.EscapeString(title) + "</h1>\n" + body + "\n"
	temp, err := os.CreateTemp(a.postsDir, ".post-*.tmp")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.WriteString(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Chmod(0644); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, filepath.Join(a.postsDir, filename))
}
