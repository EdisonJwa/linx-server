package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// deleteJSONError decodes the machine-readable refusal DELETE returns when the
// client asks for JSON.
type deleteJSONError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func decodeDeleteJSONError(t *testing.T, body []byte) deleteJSONError {
	t.Helper()

	var got deleteJSONError
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, body)
	}
	if got.Error == "" {
		t.Fatal("the JSON refusal has no error message")
	}
	return got
}

func TestDeleteRefusalJSON(t *testing.T) {
	setupTestConfig(t)
	mux := setup()

	const deleteKey = "correct-delete-key"
	w := routeRequest(mux, "PUT", "/upload/delete-json.txt", strings.NewReader("content"), map[string]string{
		"Linx-Delete-Key": deleteKey,
		"Accept":          "application/json",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /upload/delete-json.txt = %d, want 200 (body: %s)", w.Code, w.Body.String())
	}

	cases := []struct {
		name   string
		header string
	}{
		{"missing", ""},
		{"wrong", "not-the-delete-key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{"Accept": "application/json"}
			if tc.header != "" {
				headers["Linx-Delete-Key"] = tc.header
			}
			w := routeRequest(mux, "DELETE", "/delete-json.txt", nil, headers)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("DELETE = %d, want 401", w.Code)
			}
			if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
				t.Fatalf("Content-Type = %q, want application/json", got)
			}
			got := decodeDeleteJSONError(t, w.Body.Bytes())
			if got.Code != "invalid_delete_key" {
				t.Fatalf("code = %q, want invalid_delete_key", got.Code)
			}
		})
	}

	// A client that did not ask for JSON keeps the existing HTML 401.
	w = routeRequest(mux, "DELETE", "/delete-json.txt", nil, map[string]string{
		"Linx-Delete-Key": "not-the-delete-key",
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("DELETE without Accept JSON = %d, want 401", w.Code)
	}
	if got := w.Header().Get("Content-Type"); strings.HasPrefix(got, "application/json") {
		t.Fatalf("a non-JSON DELETE was answered with %q", got)
	}

	w = routeRequest(mux, "DELETE", "/delete-json.txt", nil, map[string]string{
		"Linx-Delete-Key": deleteKey,
	})
	if w.Code != http.StatusOK || w.Body.String() != "DELETED" {
		t.Fatalf("DELETE with the key = %d %q, want 200 DELETED", w.Code, w.Body.String())
	}
}

func TestDeleteAPIKeyRequiredJSON(t *testing.T) {
	setupTestConfig(t)
	key := "delete-api-key"
	Config.AuthFile = writeAuthFile(t, key)
	mux := setup()

	const deleteKey = "another-delete-key"
	w := routeRequest(mux, "PUT", "/upload/delete-api.txt", strings.NewReader("content"), map[string]string{
		"Linx-Api-Key":    key,
		"Linx-Delete-Key": deleteKey,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /upload/delete-api.txt = %d, want 200 (body: %s)", w.Code, w.Body.String())
	}

	for _, apiKey := range []string{"", "wrong-api-key"} {
		headers := map[string]string{"Accept": "application/json"}
		if apiKey != "" {
			headers["Linx-Api-Key"] = apiKey
		}
		w := routeRequest(mux, "DELETE", "/delete-api.txt", nil, headers)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("DELETE with API key %q = %d, want 401", apiKey, w.Code)
		}
		got := decodeDeleteJSONError(t, w.Body.Bytes())
		if got.Code != "api_key_required" {
			t.Fatalf("code = %q, want api_key_required", got.Code)
		}
	}

	// With the API key, a wrong delete key is the delete key's own error.
	w = routeRequest(mux, "DELETE", "/delete-api.txt", nil, map[string]string{
		"Accept":          "application/json",
		"Linx-Api-Key":    key,
		"Linx-Delete-Key": "wrong-delete-key",
	})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("DELETE with a wrong delete key = %d, want 401", w.Code)
	}
	if got := decodeDeleteJSONError(t, w.Body.Bytes()); got.Code != "invalid_delete_key" {
		t.Fatalf("code = %q, want invalid_delete_key", got.Code)
	}

	w = routeRequest(mux, "DELETE", "/delete-api.txt", nil, map[string]string{
		"Linx-Api-Key":    key,
		"Linx-Delete-Key": deleteKey,
	})
	if w.Code != http.StatusOK || w.Body.String() != "DELETED" {
		t.Fatalf("DELETE with both keys = %d %q, want 200 DELETED", w.Code, w.Body.String())
	}
}
