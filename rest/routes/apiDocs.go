package routes

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"

	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	requestlogger "github.com/RedHatInsights/chrome-service-backend/rest/logger"
	"github.com/RedHatInsights/chrome-service-backend/rest/service"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"
	"github.com/go-chi/chi/v5"
)

func GetApiDocs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	content, err := service.LoadApiDocsJSON(database.DB.WithContext(r.Context()))
	var docs service.ApiDocs
	bundle := r.URL.Query().Get("bundle")
	if err == nil && bundle != "" {
		err = json.Unmarshal([]byte(content), &docs)
	}
	if err != nil {
		requestlogger.LogFor(r.Context()).WithField("error_type", fmt.Sprintf("%T", err)).Error("API docs read failed")
		w.WriteHeader(http.StatusInternalServerError)
		if err := json.NewEncoder(w).Encode(util.ErrorResponse{Errors: []string{"failed to read API docs"}}); err != nil {
			requestlogger.LogFor(r.Context()).WithField("error_type", fmt.Sprintf("%T", err)).Error("API docs error response failed")
		}
		return
	}
	w.Header().Set("Cache-Control", "max-age=3600")
	if bundle == "" {
		if _, err := io.WriteString(w, content); err != nil {
			requestlogger.LogFor(r.Context()).WithField("error_type", fmt.Sprintf("%T", err)).Error("API docs response write failed")
		}
		return
	}
	filtered := make(service.ApiDocs)
	for name, entries := range docs {
		for _, entry := range entries {
			if slices.Contains(entry.BundleLabels, bundle) {
				filtered[name] = append(filtered[name], entry)
			}
		}
	}
	if err := json.NewEncoder(w).Encode(filtered); err != nil {
		requestlogger.LogFor(r.Context()).WithField("error_type", fmt.Sprintf("%T", err)).Error("API docs response encoding failed")
	}
}

func MakeApiDocsRoutes(sub chi.Router) {
	sub.Get("/", GetApiDocs)
}
