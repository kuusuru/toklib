package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const genrePageSize = 24

// GenreView is the public /genre/{slug} page: one canonical genre and its dramas.
type GenreView struct {
	Title      string
	Genre      Genre
	Items      []DramaItemView
	Total      int
	NextOffset int
	HasMore    bool
}

func (s *Server) handleGenrePage(w http.ResponseWriter, r *http.Request) {
	slug := CleanText(r.PathValue("slug"), 60)
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	if offset < 0 {
		offset = 0
	}
	g, ok, err := s.st.GenreBySlug(slug)
	if err != nil {
		s.render(w, "genre", GenreView{Title: "Genre"}, http.StatusInternalServerError)
		return
	}
	if !ok {
		s.render(w, "genre", GenreView{Title: "Genre"}, http.StatusNotFound)
		return
	}
	rows, total, err := s.st.GenreCatalog(g.Slug, offset, genrePageSize)
	if err != nil {
		s.render(w, "genre", GenreView{Title: g.Name, Genre: g}, http.StatusInternalServerError)
		return
	}
	v := GenreView{Title: g.Name, Genre: g, Total: total}
	for _, row := range rows {
		v.Items = append(v.Items, dramaItemView(row.Drama, row.Rank))
	}
	v.NextOffset = offset + len(rows)
	v.HasMore = v.NextOffset < total
	w.Header().Set("Cache-Control", "public, s-maxage=30, stale-while-revalidate=60")
	s.render(w, "genre", v, http.StatusOK)
}

// AdminGenresView is the admin genre editor: the genre list, plus one drama's genre rows
// when ?drama= is set.
type AdminGenresView struct {
	Title       string
	Genres      []Genre
	Notice      string
	Error       string
	DramaID     string
	DramaTitle  string
	DramaGenres []Genre
	SignedIn    bool
}

func (s *Server) handleAdminGenresPage(w http.ResponseWriter, r *http.Request) {
	genres, err := s.st.GenreList()
	v := AdminGenresView{Title: "Admin · Genres", Genres: genres, SignedIn: s.viewer(r).SignedIn()}
	if err != nil {
		v.Error = "Could not read genres."
	}
	switch r.URL.Query().Get("done") {
	case "rename":
		v.Notice = "Genre renamed."
	case "merge":
		v.Notice = "Genres merged."
	case "assign":
		v.Notice = "Genre assigned to the drama."
	case "remove":
		v.Notice = "Genre removed from the drama."
	}
	if e := r.URL.Query().Get("error"); e != "" {
		v.Error = e
	}
	if id, ok := CanonicalVideoID(r.URL.Query().Get("drama")); ok {
		v.DramaID = id
		if row, exists, _ := s.st.CatalogGet(id); exists {
			v.DramaTitle = row.Title
		}
		v.DramaGenres, _ = s.st.GenresForDrama(id)
	}
	s.render(w, "admin_genres", v, http.StatusOK)
}

func (s *Server) adminGenresDone(w http.ResponseWriter, r *http.Request, done string, err error) {
	q := url.Values{}
	if err != nil {
		q.Set("error", err.Error())
	} else {
		q.Set("done", done)
	}
	if d := strings.TrimSpace(r.FormValue("drama")); d != "" {
		q.Set("drama", d)
	}
	http.Redirect(w, r, "/admin/genres?"+q.Encode(), http.StatusSeeOther)
}

func (s *Server) handleAdminGenreRename(w http.ResponseWriter, r *http.Request) {
	slug, name := r.FormValue("slug"), r.FormValue("name")
	_, err := s.st.GenreRename(slug, name)
	if err == nil {
		s.auditAdmin(r, "genre.rename", slug, slug, name)
	}
	s.adminGenresDone(w, r, "rename", err)
}

func (s *Server) handleAdminGenreMerge(w http.ResponseWriter, r *http.Request) {
	from, into := r.FormValue("from"), r.FormValue("into")
	_, err := s.st.GenreMerge(from, into)
	if err == nil {
		s.auditAdmin(r, "genre.merge", from, from, into)
	}
	s.adminGenresDone(w, r, "merge", err)
}

func (s *Server) handleAdminGenreAssign(w http.ResponseWriter, r *http.Request) {
	drama, slug := r.FormValue("drama"), r.FormValue("slug")
	err := s.st.GenreAssign(drama, slug)
	if err == nil {
		s.auditAdmin(r, "genre.assign", drama, "", slug)
	}
	s.adminGenresDone(w, r, "assign", err)
}

func (s *Server) handleAdminGenreRemove(w http.ResponseWriter, r *http.Request) {
	drama, slug := r.FormValue("drama"), r.FormValue("slug")
	err := s.st.GenreUnassign(drama, slug)
	if err == nil {
		s.auditAdmin(r, "genre.remove", drama, slug, "")
	}
	s.adminGenresDone(w, r, "remove", err)
}
