// Package httpx holds the HTTP cross-cutting pieces: the response envelope, the security headers,
// request logging, last-resort recovery and the web-app handler.
package httpx

import (
	"encoding/json"
	"net/http"
)

// Error codes of the API contract (runner standards/api-conventions.md).
const (
	CodeBadRequest          = "BAD_REQUEST"
	CodeValidationError     = "VALIDATION_ERROR"
	CodeUnauthorized        = "UNAUTHORIZED"
	CodeForbidden           = "FORBIDDEN"
	CodeNotFound            = "NOT_FOUND"
	CodeMethodNotAllowed    = "METHOD_NOT_ALLOWED"
	CodeConflict            = "CONFLICT"
	CodeUnprocessableEntity = "UNPROCESSABLE_ENTITY"
	CodeTooManyRequests     = "TOO_MANY_REQUESTS"
	CodeInternalServerError = "INTERNAL_SERVER_ERROR"
	CodeServiceUnavailable  = "SERVICE_UNAVAILABLE"
)

const (
	statusSuccess = "Success"
	statusError   = "Error"
)

// envelope is the one response shape every API endpoint returns.
type envelope struct {
	Status  string `json:"status"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

// Page describes one page of a paginated list.
type Page struct {
	Skip  int `json:"skip"`
	Take  int `json:"take"`
	Total int `json:"total"`
}

type paged struct {
	Items any  `json:"items"`
	Page  Page `json:"page"`
}

// Success writes `{status: "Success", message: "OK", data}` with the given HTTP status.
func Success(w http.ResponseWriter, status int, data any) {
	write(w, status, envelope{Status: statusSuccess, Message: "OK", Data: data})
}

// SuccessPaged writes a success envelope whose data is `{items, page: {skip, take, total}}`.
func SuccessPaged(w http.ResponseWriter, items any, page Page) {
	Success(w, http.StatusOK, paged{Items: items, Page: page})
}

// Failure writes `{status: "Error", code, message, data: null}` with the given HTTP status.
func Failure(w http.ResponseWriter, status int, code, message string) {
	write(w, status, envelope{Status: statusError, Code: code, Message: message, Data: nil})
}

// FailureWithData writes an error envelope whose data carries details the client formats into its
// message, e.g. `{limit}` of a limit error.
func FailureWithData(w http.ResponseWriter, status int, code, message string, data any) {
	write(w, status, envelope{Status: statusError, Code: code, Message: message, Data: data})
}

func write(w http.ResponseWriter, status int, body envelope) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
