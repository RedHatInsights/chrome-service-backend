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

func TestApiDocs(t *testing.T) {
	client := NewTestClient(t, GetConfig())
	response, body, err := client.GET(APIBasePath + "/api-docs")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode)
	var docs map[string][]struct {
		URL          string          `json:"url"`
		BundleLabels []string        `json:"bundleLabels"`
		Spec         json.RawMessage `json:"spec"`
	}
	require.NoError(t, json.Unmarshal(body, &docs))
	require.NotNil(t, docs)
	if os.Getenv("E2E_EXPECT_API_DOCS") == "true" {
		require.NotEmpty(t, docs, "expected a published API docs snapshot")
	}
	for name, entries := range docs {
		for _, entry := range entries {
			assert.NotEmpty(t, entry.URL)
			assert.True(t, json.Valid(entry.Spec))
			if len(entry.BundleLabels) == 0 {
				continue
			}
			bundle := entry.BundleLabels[0]
			filteredResponse, filteredBody, err := client.GET(APIBasePath + "/api-docs?bundle=" + url.QueryEscape(bundle))
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, filteredResponse.StatusCode)
			var filtered map[string][]struct {
				BundleLabels []string `json:"bundleLabels"`
			}
			require.NoError(t, json.Unmarshal(filteredBody, &filtered))
			require.Contains(t, filtered, name)
			for _, matches := range filtered {
				for _, match := range matches {
					assert.Contains(t, match.BundleLabels, bundle)
				}
			}
			return
		}
	}
}
