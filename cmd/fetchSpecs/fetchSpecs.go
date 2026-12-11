package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/service"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

//go:embed schemas/*.json
var specSchemas embed.FS

type httpStatusError struct{ status int }

func (e *httpStatusError) Error() string { return fmt.Sprintf("HTTP %d", e.status) }

type noExternalSchemaLoader struct{}

func (noExternalSchemaLoader) Load(string) (any, error) {
	return nil, errors.New("external schema loading disabled")
}

func compileSpecSchemas() (map[string]*jsonschema.Schema, error) {
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(noExternalSchemaLoader{})
	schemas := make(map[string]*jsonschema.Schema)
	for _, version := range []string{"swagger-2.0", "openapi-3.0", "openapi-3.1", "openapi-3.2"} {
		name := "schemas/" + version + ".json"
		data, err := specSchemas.ReadFile(name)
		if err != nil {
			return nil, err
		}
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if err := compiler.AddResource(name, doc); err != nil {
			return nil, err
		}
		schema, err := compiler.Compile(name)
		if err != nil {
			return nil, fmt.Errorf("compile %s: %w", version, err)
		}
		schemas[version] = schema
	}
	return schemas, nil
}

func validateSpec(body []byte, schemas map[string]*jsonschema.Schema) error {
	if !utf8.Valid(body) {
		return errors.New("document is not valid UTF-8")
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return err
	}
	obj, ok := doc.(map[string]any)
	if !ok {
		return errors.New("document must be an object")
	}
	var schema *jsonschema.Schema
	if swagger, ok := obj["swagger"].(string); ok && swagger == "2.0" {
		schema = schemas["swagger-2.0"]
	} else if version, ok := obj["openapi"].(string); ok {
		for _, minor := range []string{"3.0", "3.1", "3.2"} {
			if strings.HasPrefix(version, minor+".") {
				schema = schemas["openapi-"+minor]
				break
			}
		}
	}
	if schema == nil {
		return errors.New("unsupported OpenAPI version")
	}
	return schema.Validate(doc)
}

const (
	indexURL       = "https://console.redhat.com/api/chrome-service/v1/static/api-specs-generated.json"
	envHTTPTimeout = "FETCH_SPECS_TIMEOUT"
	defaultTimeout = 60 * time.Second
	maxBodySize    = 32 << 20
	maxIndexSize   = 1 << 20
	maxSpecsSize   = 4 << 20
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
	if err := runRefresh(database.DB, &http.Client{Timeout: getHTTPTimeout()}, indexURL); err != nil {
		logrus.WithError(err).Fatal("API docs refresh failed; previous snapshot retained")
	}
}

func runRefresh(db *gorm.DB, client *http.Client, source string) error {
	err := refresh(db, client, source)
	if errors.Is(err, service.ErrStaleApiDocsRefresh) {
		logrus.Info("API docs refresh superseded; snapshot retained")
		return nil
	}
	if err != nil {
		return err
	}
	logrus.Info("API docs refresh published")
	return nil
}

func refresh(db *gorm.DB, client *http.Client, source string) error {
	refreshID, err := service.StartApiDocsRefresh(db)
	if err != nil {
		return fmt.Errorf("start API docs refresh: %w", err)
	}
	schemas, err := compileSpecSchemas()
	if err != nil {
		return fmt.Errorf("initialize API spec validation: %w", err)
	}
	body, base, err := fetchURLLimitWithFinalURL(client, source, maxIndexSize)
	if err != nil {
		return fmt.Errorf("fetch API docs index: %w", err)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(body, &entries); err != nil {
		return fmt.Errorf("parse API docs index: %w", err)
	}
	docs := make(service.ApiDocs)
	totalSize := 0
	for _, raw := range entries {
		var entry apiSpecInput
		if err := json.Unmarshal(raw, &entry); err != nil {
			logrus.Warn("skipping malformed API docs index entry")
			continue
		}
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
		body, err := fetchURLLimit(client, resolved.String(), maxSpecsSize-totalSize)
		if err != nil {
			var sizeErr *bodySizeError
			if errors.As(err, &sizeErr) {
				return fmt.Errorf("API docs aggregate exceeds %d bytes: %w", maxSpecsSize, err)
			}
			fields := logrus.Fields{"frontend": entry.FrontendName, "error_type": fmt.Sprintf("%T", err)}
			var statusErr *httpStatusError
			if errors.As(err, &statusErr) {
				fields["http_status"] = statusErr.status
			}
			logrus.WithFields(fields).Warn("API spec download failed")
			continue
		}
		if err := validateSpec(body, schemas); err != nil {
			logrus.WithField("frontend", entry.FrontendName).Warn("API spec response failed versioned schema validation")
			continue
		}
		totalSize += len(body)
		docs[entry.FrontendName] = append(docs[entry.FrontendName], service.ApiDocEntry{
			URL: entry.URL, BundleLabels: entry.BundleLabels, Spec: json.RawMessage(body),
		})
	}
	if len(docs) == 0 {
		return fmt.Errorf("no API specs downloaded successfully")
	}
	if err := service.PublishApiDocs(db, docs, refreshID); err != nil {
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
	return fetchURLLimit(client, address, maxBodySize)
}

type bodySizeError struct{ limit int }

func (e *bodySizeError) Error() string { return fmt.Sprintf("response exceeds %d bytes", e.limit) }

func fetchURLLimit(client *http.Client, address string, limit int) ([]byte, error) {
	body, _, err := fetchURLLimitWithFinalURL(client, address, limit)
	return body, err
}

func fetchURLLimitWithFinalURL(client *http.Client, address string, limit int) ([]byte, *url.URL, error) {
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	if err := validateOrigin(req.URL); err != nil {
		return nil, nil, err
	}
	// Copy the caller's client so all redirect hops obey the same policy without
	// mutating shared client state or bypassing its existing redirect callback.
	checkedClient := *client
	checkedClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := validateOrigin(req.URL); err != nil {
			return err
		}
		if client.CheckRedirect != nil {
			if err := client.CheckRedirect(req, via); err != nil {
				return err
			}
			return validateOrigin(req.URL)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	req.Header.Set("Accept", "application/json")
	res, err := checkedClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, nil, &httpStatusError{status: res.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > limit {
		return nil, nil, &bodySizeError{limit: limit}
	}
	return body, res.Request.URL, nil
}

func validateOrigin(u *url.URL) error {
	if u.Scheme != "https" || u.User != nil || (u.Host != "console.redhat.com" && u.Host != "console.redhat.com:443") {
		return errors.New("URL origin is not approved")
	}
	return nil
}
