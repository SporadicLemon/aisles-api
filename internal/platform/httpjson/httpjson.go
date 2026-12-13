// Package httpjson writes JSON responses and the API's error shape.
package httpjson

import (
	"encoding/json"
	"net/http"
)

// Write sends v as JSON with the given status.
func Write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error sends {"error":{"code":…,"message":…}}. Code is a stable snake_case id for clients;
// message is a sentence for people.
func Error(w http.ResponseWriter, status int, code, message string) {
	Write(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}
