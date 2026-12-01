package server

import (
	"net/http"
	"net/url"
	"strconv"

	"jove.run/jove/internal/api"
)

// memberRoutes serves invites, roles, removing members and handing a group
// on. The rules live in the store.
func (s *Server) memberRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/groups/{group}/invites", s.createInvite)
	mux.HandleFunc("GET /v1/groups/{group}/invites", s.listInvites)
	mux.HandleFunc("DELETE /v1/groups/{group}/invites/{id}", s.revokeInvite)
	mux.HandleFunc("PATCH /v1/groups/{group}/members/{handle}", s.setMemberRole)
	mux.HandleFunc("DELETE /v1/groups/{group}/members/{handle}", s.removeMember)
	mux.HandleFunc("PUT /v1/groups/{group}/primary-owner", s.transferGroup)
	// Anyone holding a link may look at it; accepting needs a signed-in person.
	mux.HandleFunc("GET /v1/invites/{code}", s.invitePreview)
	mux.HandleFunc("POST /v1/invites/{code}/accept", s.acceptInvite)
}

// inviteURL is the link people open to accept an invite.
func (s *Server) inviteURL(code string) string {
	return s.cfg.PublicURL + "/invite/" + url.PathEscape(code)
}

func (s *Server) createInvite(w http.ResponseWriter, r *http.Request) {
	var req api.CreateInviteRequest
	if !s.decode(w, r, &req) {
		return
	}
	inv, err := s.store.CreateInvite(r.Context(), s.actor(r), r.PathValue("group"), req)
	if err == nil {
		inv.URL = s.inviteURL(inv.Code)
	}
	s.respond(w, r, http.StatusCreated, inv, err)
}

func (s *Server) listInvites(w http.ResponseWriter, r *http.Request) {
	invites, err := s.store.ListInvites(r.Context(), s.actor(r), r.PathValue("group"))
	s.respond(w, r, http.StatusOK, invites, err)
}

func (s *Server) revokeInvite(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.replyError(w, http.StatusNotFound, api.CodeNotFound, "no such invite")
		return
	}
	if err := s.store.RevokeInvite(r.Context(), s.actor(r), r.PathValue("group"), id); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setMemberRole(w http.ResponseWriter, r *http.Request) {
	var req api.SetRoleRequest
	if !s.decode(w, r, &req) {
		return
	}
	m, err := s.store.SetMemberRole(r.Context(), s.actor(r), r.PathValue("group"), r.PathValue("handle"), req.Role)
	if err == nil {
		s.hub.notify() // a demotion may have put tasks back in the queue
	}
	s.respond(w, r, http.StatusOK, m, err)
}

func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) {
	if err := s.store.RemoveMember(r.Context(), s.actor(r), r.PathValue("group"), r.PathValue("handle")); err != nil {
		s.respond(w, r, 0, nil, err)
		return
	}
	s.hub.notify() // tasks their runners held are back in the queue
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) transferGroup(w http.ResponseWriter, r *http.Request) {
	var req api.TransferRequest
	if !s.decode(w, r, &req) {
		return
	}
	g, err := s.store.TransferPrimaryOwner(r.Context(), s.actor(r), r.PathValue("group"), req.Handle)
	s.respond(w, r, http.StatusOK, g, err)
}

func (s *Server) invitePreview(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.InvitePreview(r.Context(), s.actor(r), r.PathValue("code"))
	s.respond(w, r, http.StatusOK, p, err)
}

func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	g, err := s.store.AcceptInvite(r.Context(), s.actor(r), r.PathValue("code"))
	s.respond(w, r, http.StatusOK, g, err)
}
