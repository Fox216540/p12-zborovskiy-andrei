package main

import (
	"encoding/xml"
	"net/http"
	"strings"
	"time"
)

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	Items       []rssItem `xml:"item"`
}

type rssItem struct {
	Title       string  `xml:"title"`
	Link        string  `xml:"link"`
	GUID        rssGUID `xml:"guid"`
	PubDate     string  `xml:"pubDate"`
	Description string  `xml:"description"`
}

type rssGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Value       string `xml:",chardata"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Link    atomLink    `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
}

type atomEntry struct {
	Title   string   `xml:"title"`
	ID      string   `xml:"id"`
	Updated string   `xml:"updated"`
	Link    atomLink `xml:"link"`
	Summary string   `xml:"summary"`
}

func (a *app) rss(w http.ResponseWriter, r *http.Request) {
	posts, err := a.allPosts()
	if err != nil {
		http.Error(w, "No se pudo generar RSS", http.StatusInternalServerError)
		return
	}
	channelLink := strings.TrimRight(a.siteURL.String(), "/") + "/"
	feed := rssFeed{Version: "2.0", Channel: rssChannel{Title: "Blog de Andrei", Link: channelLink, Description: "Blog de Andrei"}}
	for _, p := range posts {
		itemURL := feedURL(a.siteURL, p.URL)
		feed.Channel.Items = append(feed.Channel.Items, rssItem{
			Title: p.Title, Link: itemURL, GUID: rssGUID{IsPermaLink: "true", Value: itemURL},
			PubDate: p.Date.UTC().Format(time.RFC1123Z), Description: p.Summary,
		})
	}
	w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
	w.Write([]byte(xml.Header))
	if err := xml.NewEncoder(w).Encode(feed); err != nil {
		return
	}
}

func (a *app) atom(w http.ResponseWriter, r *http.Request) {
	posts, err := a.allPosts()
	if err != nil {
		http.Error(w, "No se pudo generar Atom", http.StatusInternalServerError)
		return
	}
	updated := time.Now().UTC()
	if len(posts) > 0 {
		updated = posts[0].Date.UTC()
	}
	channelLink := strings.TrimRight(a.siteURL.String(), "/") + "/"
	feed := atomFeed{Title: "Blog de Andrei", ID: channelLink, Updated: updated.Format(time.RFC3339), Link: atomLink{Href: channelLink}}
	for _, p := range posts {
		itemURL := feedURL(a.siteURL, p.URL)
		feed.Entries = append(feed.Entries, atomEntry{
			Title: p.Title, ID: itemURL, Updated: p.Date.UTC().Format(time.RFC3339), Link: atomLink{Href: itemURL}, Summary: p.Summary,
		})
	}
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	w.Write([]byte(xml.Header))
	if err := xml.NewEncoder(w).Encode(feed); err != nil {
		return
	}
}
