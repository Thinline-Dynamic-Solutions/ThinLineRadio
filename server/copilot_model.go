package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// copilotPreferredModels is tried in order when no Admin Assistant model is
// set. The assistant does multi-step work, which small models handle poorly,
// so it uses the strongest model the operator's key can reach. Sol is OpenAI's
// recommended tier for agents; Astra costs about four times as much and can
// be chosen explicitly.
var copilotPreferredModels = []string{
	"gpt-6.2-sol",
	"gpt-6.1-sol",
	"gpt-6-sol",
	"gpt-5.6-sol",
	"gpt-5.5",
	"gpt-5.4",
	"gpt-5.2",
	"gpt-5.1",
	"gpt-5",
	"gpt-4.1",
	"gpt-4o",
}

type copilotModelCache struct {
	mu        sync.Mutex
	key       string
	available map[string]bool
	fetched   time.Time
	failed    map[string]time.Time
}

var copilotModels = &copilotModelCache{failed: map[string]time.Time{}}

// copilotAssistantModels returns the models to try, best first.
func (controller *Controller) copilotAssistantModels() []string {
	oai := controller.Options.OpenAIIntegration
	if m := strings.TrimSpace(oai.AssistantModel); m != "" {
		return []string{m}
	}
	fallback := oai.resolvedChatModel()
	available := copilotModels.list(resolveOpenAIBaseURL(oai.BaseURL), strings.TrimSpace(oai.APIKey))

	out := []string{}
	for _, m := range copilotPreferredModels {
		if available[m] && !copilotModels.recentlyFailed(m) {
			out = append(out, m)
		}
	}
	if len(out) == 0 && len(available) == 0 {
		// The models list is unavailable (some compatible endpoints don't
		// offer it), so try the preferred models directly.
		for _, m := range copilotPreferredModels {
			if !copilotModels.recentlyFailed(m) {
				out = append(out, m)
			}
		}
	}
	for _, m := range out {
		if m == fallback {
			return out
		}
	}
	return append(out, fallback)
}

func (c *copilotModelCache) list(baseURL, apiKey string) map[string]bool {
	if apiKey == "" {
		return nil
	}
	cacheKey := baseURL + "\x00" + apiKey
	c.mu.Lock()
	if c.key == cacheKey && time.Since(c.fetched) < time.Hour {
		av := c.available
		c.mu.Unlock()
		return av
	}
	c.mu.Unlock()

	av := map[string]bool{}
	req, err := http.NewRequest(http.MethodGet, baseURL+"/v1/models", nil)
	if err == nil {
		req.Header.Set("Authorization", "Bearer "+apiKey)
		client := &http.Client{Timeout: 15 * time.Second}
		if resp, err := client.Do(req); err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			var parsed struct {
				Data []struct {
					ID string `json:"id"`
				} `json:"data"`
			}
			if resp.StatusCode == http.StatusOK && json.Unmarshal(body, &parsed) == nil {
				for _, m := range parsed.Data {
					av[m.ID] = true
				}
			}
		}
	}

	c.mu.Lock()
	c.key = cacheKey
	c.available = av
	c.fetched = time.Now()
	c.mu.Unlock()
	return av
}

func (c *copilotModelCache) markFailed(model string) {
	c.mu.Lock()
	c.failed[model] = time.Now()
	c.mu.Unlock()
}

func (c *copilotModelCache) recentlyFailed(model string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.failed[model]
	return ok && time.Since(t) < time.Hour
}

// copilotModelUnavailable reports whether an error means this model can't be
// used with the key (not found, no access), as opposed to a passing failure.
func copilotModelUnavailable(err error) bool {
	if err == nil {
		return false
	}
	e := strings.ToLower(err.Error())
	if strings.Contains(e, "status 404") {
		return true
	}
	for _, s := range []string{"model_not_found", "does not exist", "do not have access", "not supported", "unsupported_model", "invalid model"} {
		if strings.Contains(e, s) && strings.Contains(e, "model") {
			return true
		}
	}
	return false
}

// copilotCompletion calls the best available model, moving down the list when
// a model turns out to be unavailable for this key.
func (controller *Controller) copilotCompletion(models []string, messages []OpenAIChatMessage, tools []openAIToolDef) (*OpenAIChatMessage, string, error) {
	var lastErr error
	for _, m := range models {
		if len(models) > 1 && copilotModels.recentlyFailed(m) {
			continue
		}
		reply, err := controller.openAIChatCompletionModel(m, messages, tools)
		if err == nil {
			return reply, m, nil
		}
		lastErr = err
		if !copilotModelUnavailable(err) {
			return nil, m, err
		}
		copilotModels.markFailed(m)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no assistant model available")
	}
	return nil, "", lastErr
}
