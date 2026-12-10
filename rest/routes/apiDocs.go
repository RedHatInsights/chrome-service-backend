package routes

import (
	"encoding/json"
	"fmt"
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
	docs, err := service.LoadApiDocs(database.DB.WithContext(r.Context()))
	if err != nil {
		requestlogger.LogFor(r.Context()).WithField("error_type", fmt.Sprintf("%T", err)).Error("API docs read failed")
		w.WriteHeader(http.StatusInternalServerError)
		if err := json.NewEncoder(w).Encode(util.ErrorResponse{Errors: []string{"failed to read API docs"}}); err != nil {
			requestlogger.LogFor(r.Context()).WithField("error_type", fmt.Sprintf("%T", err)).Error("API docs error response failed")
		}
		return
	}
	if bundle := r.URL.Query().Get("bundle"); bundle != "" {
		filtered := make(service.ApiDocs)
		for name, entries := range docs {
			for _, entry := range entries {
				if slices.Contains(entry.BundleLabels, bundle) {
					filtered[name] = append(filtered[name], entry)
				}
			}
		}
		docs = filtered
	}
	w.Header().Set("Cache-Control", "max-age=3600")
	if err := json.NewEncoder(w).Encode(docs); err != nil {
		requestlogger.LogFor(r.Context()).WithField("error_type", fmt.Sprintf("%T", err)).Error("API docs response encoding failed")
	}
}

func MakeApiDocsRoutes(sub chi.Router) {
	sub.Get("/", GetApiDocs)
}
