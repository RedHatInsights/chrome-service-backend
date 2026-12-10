package e2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type apiDocEntry struct {
	URL          string          `json:"url"`
	BundleLabels []string        `json:"bundleLabels"`
	Spec         json.RawMessage `json:"spec"`
}

func TestApiDocs(t *testing.T) {
	client := NewTestClient(t, GetConfig())
	response, body, err := client.GET(APIBasePath + "/api-docs")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode)
	var docs map[string][]apiDocEntry
	require.NoError(t, json.Unmarshal(body, &docs))
	require.NotNil(t, docs)
	if os.Getenv("E2E_EXPECT_API_DOCS") == "true" {
		require.NotEmpty(t, docs, "expected a published API docs snapshot")
	}
	labels := make(map[string]bool)
	for _, entries := range docs {
		for _, entry := range entries {
			assert.NotEmpty(t, entry.URL)
			assert.True(t, json.Valid(entry.Spec))
			for _, label := range entry.BundleLabels {
				if label != "" { // An empty bundle query means no filtering.
					labels[label] = true
				}
			}
		}
	}
	if os.Getenv("E2E_EXPECT_API_DOCS") == "true" {
		require.NotEmpty(t, labels, "expected at least one bundle label to test filtering")
	}
	for bundle := range labels {
		t.Run(bundle, func(t *testing.T) {
			expected := make(map[string][]apiDocEntry)
			for name, entries := range docs {
				for _, entry := range entries {
					for _, label := range entry.BundleLabels {
						if label == bundle {
							expected[name] = append(expected[name], entry)
							break
						}
					}
				}
			}
			filteredResponse, filteredBody, err := client.GET(APIBasePath + "/api-docs?bundle=" + url.QueryEscape(bundle))
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, filteredResponse.StatusCode)
			var filtered map[string][]apiDocEntry
			require.NoError(t, json.Unmarshal(filteredBody, &filtered))
			assert.Equal(t, expected, filtered)
		})
	}
}
