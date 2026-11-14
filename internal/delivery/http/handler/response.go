package handler

import (
	"errors"
	"log"
	"net/http"
	"reflect"

	"github.com/financial-planning/internal/domain"
	"github.com/gin-gonic/gin"
)

// Every JSON endpoint answers with one of two shapes.
//
// Success:
//
//	{"data": <object | array | null>, "message": "...", "meta": {...}}
//
//   - data is always present. It holds the resource, the list ([] when empty,
//     never null), or null for operations with nothing to return (deletes,
//     mark-as-read).
//   - message is present on writes only: a human-readable confirmation.
//   - meta is present on lists that carry numbers about the list itself
//     (totals, counters), never part of the payload.
//
// Error:
//
//	{"error": "...", "reason": "..."}
//
//   - error is safe to show the user. Server faults always read
//     "internal server error"; the cause is logged, never sent.
//   - reason is an optional machine-readable code.
//
// Handlers must use these helpers instead of calling c.JSON directly.

type successBody struct {
	Data    any    `json:"data"`
	Message string `json:"message,omitempty"`
	Meta    any    `json:"meta,omitempty"`
}

type errorBody struct {
	Error  string `json:"error"`
	Reason string `json:"reason,omitempty"`
}

func respond(c *gin.Context, status int, data any, message string, meta any) {
	c.JSON(status, successBody{Data: emptyIfNilSlice(data), Message: message, Meta: meta})
}

// ok answers a read.
func ok(c *gin.Context, data any) {
	respond(c, http.StatusOK, data, "", nil)
}

// okWithMeta answers a list read that also reports totals or counters.
func okWithMeta(c *gin.Context, data any, meta gin.H) {
	respond(c, http.StatusOK, data, "", meta)
}

// done answers a write that changed something but did not create it. Pass
// the resource as it now stands, or nil when nothing is left to return.
func done(c *gin.Context, data any, message string) {
	respond(c, http.StatusOK, data, message, nil)
}

// created answers a write that created exactly one resource, returned in data.
func created(c *gin.Context, data any, message string) {
	respond(c, http.StatusCreated, data, message, nil)
}

// accepted answers a request whose work continues after the response.
func accepted(c *gin.Context, data any) {
	respond(c, http.StatusAccepted, data, "", nil)
}

func fail(c *gin.Context, status int, message string) {
	c.JSON(status, errorBody{Error: message})
}

func failWithReason(c *gin.Context, status int, message, reason string) {
	c.JSON(status, errorBody{Error: message, Reason: reason})
}

// internalError logs the cause and sends the client nothing about it: driver
// and SQL messages describe the server, not anything the user can act on.
func internalError(c *gin.Context, err error) {
	log.Printf("%s %s: %v", c.Request.Method, c.FullPath(), err)
	fail(c, http.StatusInternalServerError, "internal server error")
}

// respondError maps the domain sentinels to status codes. Validation errors
// (domain.ErrInvalidInput) carry a user-facing message; anything that is not
// a recognised sentinel is a server fault.
func respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidInput):
		fail(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrNotFound):
		fail(c, http.StatusNotFound, err.Error())
	case errors.Is(err, domain.ErrConflict):
		fail(c, http.StatusConflict, err.Error())
	case errors.Is(err, domain.ErrUnauthorized):
		fail(c, http.StatusUnauthorized, err.Error())
	default:
		internalError(c, err)
	}
}

// emptyIfNilSlice turns a nil slice into an empty one so lists serialise as
// [] rather than null, sparing every client a null check.
func emptyIfNilSlice(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Slice && rv.IsNil() {
		return reflect.MakeSlice(rv.Type(), 0, 0).Interface()
	}
	return v
}

// RouteNotFound answers paths no route matches, which gin would otherwise
// answer with a plain-text body.
func RouteNotFound(c *gin.Context) {
	fail(c, http.StatusNotFound, "route not found")
}

// RecoverPanic is the gin.CustomRecovery handler. gin logs the panic and
// stack; this only replaces gin's empty 500 body with the error shape.
func RecoverPanic(c *gin.Context, _ any) {
	c.AbortWithStatusJSON(http.StatusInternalServerError, errorBody{Error: "internal server error"})
}
