package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type postDraft struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Date      string    `json:"date"`
	Content   string    `json:"content"`
	PostFile  string    `json:"post_filename,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type draftValidationError struct{ message string }

func (e *draftValidationError) Error() string { return e.message }

var draftIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{20,64}$`)

func validDraftID(id string) bool { return draftIDPattern.MatchString(id) }

func (a *app) draftPath(id string) string {
	return filepath.Join(a.draftsDir, id+".json")
}

func (a *app) readDraft(id string) (postDraft, error) {
	if !validDraftID(id) {
		return postDraft{}, os.ErrNotExist
	}
	data, err := os.ReadFile(a.draftPath(id))
	if err != nil {
		return postDraft{}, err
	}
	var draft postDraft
	if err := json.Unmarshal(data, &draft); err != nil || draft.ID != id {
		return postDraft{}, fmt.Errorf("invalid draft %s", id)
	}
	if draft.PostFile != "" && !validPostName(draft.PostFile) {
		return postDraft{}, fmt.Errorf("invalid post file in draft %s", id)
	}
	if _, err := time.Parse("2006-01-02", draft.Date); err != nil {
		return postDraft{}, fmt.Errorf("invalid date in draft %s", id)
	}
	draft.Content = sanitizeArticleHTML(draft.Content)
	return draft, nil
}

func (a *app) allDrafts() ([]postDraft, error) {
	entries, err := os.ReadDir(a.draftsDir)
	if err != nil {
		return nil, err
	}
	drafts := make([]postDraft, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		draft, err := a.readDraft(id)
		if err != nil {
			continue
		}
		drafts = append(drafts, draft)
	}
	sort.Slice(drafts, func(i, j int) bool {
		return drafts[i].UpdatedAt.After(drafts[j].UpdatedAt)
	})
	return drafts, nil
}

func (a *app) createDraft(sourceFilename string) (postDraft, error) {
	if sourceFilename != "" {
		if !validPostName(sourceFilename) {
			return postDraft{}, os.ErrNotExist
		}
		drafts, err := a.allDrafts()
		if err != nil {
			return postDraft{}, err
		}
		for _, current := range drafts {
			if current.PostFile == sourceFilename {
				return current, nil
			}
		}
	}

	today := time.Now().Format("2006-01-02")
	draft := postDraft{Date: today}
	if sourceFilename != "" {
		original, err := a.readPost(sourceFilename)
		if err != nil {
			return postDraft{}, err
		}
		draft.Title = original.Title
		draft.Date = original.Date.Format("2006-01-02")
		draft.Content = string(original.Body)
		draft.PostFile = sourceFilename
	}
	id, err := randomToken(24)
	if err != nil {
		return postDraft{}, err
	}
	draft.ID = id
	draft.UpdatedAt = time.Now().UTC()
	if err := a.writeDraft(draft); err != nil {
		return postDraft{}, err
	}
	return draft, nil
}

func (a *app) updateDraft(id, title, date, content string) (postDraft, error) {
	draft, err := a.readDraft(id)
	if err != nil {
		return postDraft{}, err
	}
	title = strings.TrimSpace(title)
	if len([]rune(title)) > 150 {
		return postDraft{}, fmt.Errorf("El título debe tener como máximo 150 caracteres.")
	}
	if len(content) > 1<<20 {
		return postDraft{}, fmt.Errorf("El artículo supera el límite de 1 MB.")
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return postDraft{}, fmt.Errorf("Selecciona una fecha válida.")
	}
	if draft.PostFile != "" {
		date = draft.Date
	}
	draft.Title = title
	draft.Date = date
	draft.Content = sanitizeArticleHTML(content)
	draft.UpdatedAt = time.Now().UTC()
	if err := a.writeDraft(draft); err != nil {
		return postDraft{}, err
	}
	return draft, nil
}

func (a *app) writeDraft(draft postDraft) error {
	if !validDraftID(draft.ID) {
		return fmt.Errorf("nombre de borrador no válido")
	}
	data, err := json.MarshalIndent(draft, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(a.draftsDir, ".draft-*.tmp")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if _, err := temp.Write(data); err != nil {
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
	return os.Rename(tempName, a.draftPath(draft.ID))
}

func (a *app) deleteDraft(id string) error {
	if _, err := a.readDraft(id); err != nil {
		return err
	}
	return os.Remove(a.draftPath(id))
}

func (a *app) publishDraft(id string) (post, error) {
	draft, err := a.readDraft(id)
	if err != nil {
		return post{}, err
	}
	cleanBody, err := validatePostInput(draft.Title, draft.Content)
	if err != nil {
		return post{}, &draftValidationError{message: err.Error()}
	}
	if draft.PostFile == "" {
		draft.PostFile, err = a.createPostFile(draft.Date, draft.Title, cleanBody)
	} else {
		err = a.savePost(draft.PostFile, draft.Title, cleanBody)
	}
	if err != nil {
		return post{}, err
	}
	if draft.PostFile != "" {
		draft.Content = cleanBody
		draft.UpdatedAt = time.Now().UTC()
		if err := a.writeDraft(draft); err != nil {
			return post{}, err
		}
	}
	published, err := a.readPost(draft.PostFile)
	if err != nil {
		return post{}, err
	}
	if err := os.Remove(a.draftPath(id)); err != nil && !os.IsNotExist(err) {
		return post{}, err
	}
	return published, nil
}
