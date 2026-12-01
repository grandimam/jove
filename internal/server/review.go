package server

import (
	"net/http"
	"strconv"

	"jove.run/jove/internal/api"
)

// reviewRoutes serves comments on tasks, approving and requesting changes.
// Comments are read as part of the task.
func (s *Server) reviewRoutes(mux *http.ServeMux) {
	const task = "/v1/projects/{owner}/{project}/tasks/{number}"
	mux.HandleFunc("POST "+task+"/comments", s.addComment)
	mux.HandleFunc("PATCH "+task+"/comments/{id}", s.editComment)
	mux.HandleFunc("DELETE "+task+"/comments/{id}", s.deleteComment)
	mux.HandleFunc("POST "+task+"/approve", s.approveTask)
	mux.HandleFunc("POST "+task+"/request-changes", s.requestChanges)
}

func (s *Server) addComment(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	var req api.CommentRequest
	if !ok || !s.decode(w, r, &req) {
		return
	}
	c, err := s.store.AddComment(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n, req)
	s.respond(w, r, http.StatusCreated, c, err)
}

func (s *Server) editComment(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	if !ok {
		return
	}
	id, ok := s.commentID(w, r)
	var req api.CommentRequest
	if !ok || !s.decode(w, r, &req) {
		return
	}
	c, err := s.store.EditComment(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n, id, req)
	s.respond(w, r, http.StatusOK, c, err)
}

func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	if !ok {
		return
	}
	id, ok := s.commentID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteComment(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n, id); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) approveTask(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	if !ok {
		return
	}
	t, err := s.store.ApproveTask(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n)
	s.respond(w, r, http.StatusOK, t, err)
}

// requestChanges sends the task back to the queue, so a waiting runner may
// pick it up right away, and has the publisher close a superseded pull
// request.
func (s *Server) requestChanges(w http.ResponseWriter, r *http.Request) {
	n, ok := s.taskNumber(w, r)
	var req api.CommentRequest
	if !ok || !s.decode(w, r, &req) {
		return
	}
	t, err := s.store.RequestChanges(r.Context(), s.actor(r), r.PathValue("owner"), r.PathValue("project"), n, req)
	if err == nil {
		s.hub.notify()
		s.wakePublisher()
	}
	s.respond(w, r, http.StatusOK, t, err)
}

func (s *Server) commentID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.replyError(w, http.StatusNotFound, api.CodeNotFound, "no such comment")
		return 0, false
	}
	return id, true
}
