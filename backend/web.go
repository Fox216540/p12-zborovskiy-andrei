package main

import (
	"html/template"
	"net/http"
)

func loadPages(path string) (*template.Template, error) {
	return template.ParseFiles(path)
}

func (a *app) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := a.pages.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, "No se pudo generar la página", http.StatusInternalServerError)
	}
}
