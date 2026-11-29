package controllers

import (
	"errors"
	"net/http"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/validation"
)

// decodeBody reads one JSON object into dst, answering 400 BAD_REQUEST when it is not one.
func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := httpx.DecodeJSON(w, r, dst); err != nil {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeBadRequest, "The request body is not valid JSON of the expected shape.")
		return false
	}
	return true
}

// validateBody applies req's struct tags, answering 400 VALIDATION_ERROR naming the first broken
// rule.
func validateBody(w http.ResponseWriter, v *validation.Validator, req any) bool {
	if err := v.Struct(req); err != nil {
		var verr *validation.Error
		message := "The request is invalid."
		if errors.As(err, &verr) {
			message = verr.Error() + "."
		}
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, message)
		return false
	}
	return true
}
