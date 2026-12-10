package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/service"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	indexURL       = "https://console.redhat.com/api/chrome-service/v1/static/api-specs-generated.json"
	envHTTPTimeout = "FETCH_SPECS_TIMEOUT"
	defaultTimeout = 60 * time.Second
	maxBodySize    = 32 << 20
)

type apiSpecInput struct {
	URL          string   `json:"url"`
	BundleLabels []string `json:"bundleLabels"`
	FrontendName string   `json:"frontendName"`
}

func main() {
	if err := database.Init(); err != nil {
		logrus.WithField("error_type", fmt.Sprintf("%T", err)).Fatal("API docs database initialization failed")
	}
	if err := refresh(database.DB, &http.Client{Timeout: getHTTPTimeout()}, indexURL); err != nil {
		logrus.WithError(err).Fatal("API docs refresh failed; previous snapshot retained")
	}
	logrus.Info("API docs refresh published")
}

func refresh(db *gorm.DB, client *http.Client, source string) error {
	body, err := fetchURL(client, source)
	if err != nil {
		return fmt.Errorf("fetch API docs index: %w", err)
	}
	var entries []apiSpecInput
	if err := json.Unmarshal(body, &entries); err != nil {
		return fmt.Errorf("parse API docs index: %w", err)
	}
	base, err := url.Parse(source)
	if err != nil {
		return fmt.Errorf("parse index URL: %w", err)
	}
	docs := make(service.ApiDocs)
	for _, entry := range entries {
		if entry.URL == "" || entry.FrontendName == "" {
			logrus.Warn("skipping API docs index entry missing URL or frontend name")
			continue
		}
		ref, err := url.Parse(entry.URL)
		if err != nil {
			logrus.WithFields(logrus.Fields{"frontend": entry.FrontendName, "error_type": fmt.Sprintf("%T", err)}).Warn("invalid API spec URL")
			continue
		}
		resolved := base.ResolveReference(ref)
		if (resolved.Scheme != "https" && resolved.Scheme != "http") || resolved.Host == "" || resolved.User != nil {
			logrus.Warn("invalid API spec URL scheme or host")
			continue
		}
		body, err := fetchURL(client, resolved.String())
		if err != nil {
			logrus.WithFields(logrus.Fields{"frontend": entry.FrontendName, "error_type": fmt.Sprintf("%T", err)}).Warn("API spec download failed")
			continue
		}
		var version struct {
			OpenAPI string `json:"openapi"`
			Swagger string `json:"swagger"`
		}
		if err := json.Unmarshal(body, &version); err != nil || (version.OpenAPI == "" && version.Swagger == "") {
			logrus.WithField("frontend", entry.FrontendName).Warn("API spec response is not an OpenAPI document")
			continue
		}
		docs[entry.FrontendName] = append(docs[entry.FrontendName], service.ApiDocEntry{
			URL: entry.URL, BundleLabels: entry.BundleLabels, Spec: json.RawMessage(body),
		})
	}
	if len(docs) == 0 {
		return fmt.Errorf("no API specs downloaded successfully")
	}
	if err := service.PublishApiDocs(db, docs); err != nil {
		return fmt.Errorf("publish API docs: %w", err)
	}
	return nil
}

func getHTTPTimeout() time.Duration {
	if seconds, err := strconv.Atoi(os.Getenv(envHTTPTimeout)); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return defaultTimeout
}

func fetchURL(client *http.Client, address string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBodySize+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBodySize {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBodySize)
	}
	return body, nil
}
