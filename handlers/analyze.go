package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

type AnalysisResult struct {
	Score   int    `json:"score"`
	Summary string `json:"summary"`
	Stats   struct {
		Critical int `json:"critical"`
		Grammar  int `json:"grammar"`
		Style    int `json:"style"`
	} `json:"stats"`
	Corrections []struct {
		Type        string `json:"type"`
		Original    string `json:"original"`
		Suggestion  string `json:"suggestion"`
		Explanation string `json:"explanation"`
		Position    struct {
			Start int `json:"start"`
			End   int `json:"end"`
		} `json:"position"`
	} `json:"corrections"`
	ImprovedText string `json:"improved_text"`
}

func AnalyzeHandler(e *core.RequestEvent) error {
	if e.Auth == nil {
		return e.JSON(http.StatusUnauthorized, map[string]string{"error": "Unauthorized"})
	}

	var req struct {
		Text    string `json:"text"`
		Context string `json:"context"`
	}
	if err := e.BindBody(&req); err != nil {
		return e.JSON(http.StatusBadRequest, map[string]string{"error": "Invalid request"})
	}
	if req.Text == "" {
		return e.JSON(http.StatusBadRequest, map[string]string{"error": "Text is required"})
	}

	// Resolve provider, API key and model from user settings
	provider, apiKey, model := resolveSettings(e, e.Auth.Id)
	if apiKey == "" {
		return e.JSON(http.StatusInternalServerError, map[string]string{"error": "No API key configured"})
	}

	// Validate: OpenRouter requires model name
	if provider == "openrouter" && model == "" {
		return e.JSON(http.StatusBadRequest, map[string]string{"error": "Model name is required for OpenRouter"})
	}

	// Call appropriate AI provider
	var analysis *AnalysisResult
	var err error

	switch provider {
	case "gemini":
		analysis, err = callGeminiAI(req.Text, req.Context, apiKey, model)
	case "openai":
		analysis, err = callOpenAIAI(req.Text, req.Context, apiKey, model)
	case "anthropic":
		analysis, err = callAnthropicAI(req.Text, req.Context, apiKey, model)
	case "openrouter":
		analysis, err = callOpenRouterAI(req.Text, req.Context, apiKey, model)
	default:
		return e.JSON(http.StatusBadRequest, map[string]string{"error": "Unsupported provider"})
	}

	if err != nil {
		return e.JSON(http.StatusInternalServerError, map[string]string{
			"error":   "Failed to analyze text",
			"details": err.Error(),
		})
	}

	// Save to history
	collection, err := e.App.FindCollectionByNameOrId("history")
	if err != nil {
		return e.JSON(http.StatusInternalServerError, map[string]string{"error": "History collection not found"})
	}

	record := core.NewRecord(collection)
	record.Set("user", e.Auth.Id)
	record.Set("original_text", req.Text)
	record.Set("analysis_json", analysis)

	if err := e.App.Save(record); err != nil {
		return e.JSON(http.StatusInternalServerError, map[string]string{"error": "Failed to save history"})
	}

	return e.JSON(http.StatusOK, analysis)
}

func resolveSettings(e *core.RequestEvent, userID string) (provider, apiKey, model string) {
	provider = "gemini"
	model = "gemini-2.0-flash"

	records, err := e.App.FindRecordsByFilter(
		"settings",
		"user = {:userId}",
		"",
		1,
		0,
		dbx.Params{"userId": userID},
	)
	if err == nil && len(records) > 0 {
		s := records[0]
		if p, _ := s.Get("provider").(string); p != "" {
			provider = p
		}
		if key, _ := s.Get("api_key").(string); key != "" {
			apiKey = key
		}
		if m, _ := s.Get("model").(string); m != "" {
			model = m
		}
	}

	// Fall back to environment variables for Gemini
	if apiKey == "" && provider == "gemini" {
		apiKey = os.Getenv("GEMINI_API_KEY")
	}

	return provider, apiKey, model
}

func callGeminiAI(text, context, apiKey, model string) (*AnalysisResult, error) {
	url := fmt.Sprintf(
		"https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s",
		model, apiKey,
	)

	systemPrompt := `You are an expert grammar and style checker. Analyze the user's text.
Return a JSON object with this exact structure:
{
  "score": number (0-100),
  "summary": string,
  "stats": { "critical": number, "grammar": number, "style": number },
  "corrections": [
    {
      "type": "spelling" | "grammar" | "style" | "wordiness",
      "original": string,
      "suggestion": string,
      "explanation": string,
      "position": { "start": number, "end": number }
    }
  ],
  "improved_text": string
}
Return only valid JSON. No markdown formatting.`

	userText := text
	if context != "" {
		userText = fmt.Sprintf("Context: %s\n\nText to analyze: %s", context, text)
	}

	reqBody := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]any{
				{"text": systemPrompt},
			},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]any{{"text": userText}},
			},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
		},
	}

	return callAI(url, reqBody, parseGeminiResponse)
}

func callOpenAIAI(text, context, apiKey, model string) (*AnalysisResult, error) {
	url := "https://api.openai.com/v1/chat/completions"
	if model == "" {
		model = "gpt-4"
	}

	systemPrompt := `You are an expert grammar and style checker. Analyze the user's text.
Return a JSON object with this exact structure:
{
  "score": number (0-100),
  "summary": string,
  "stats": { "critical": number, "grammar": number, "style": number },
  "corrections": [
    {
      "type": "spelling" | "grammar" | "style" | "wordiness",
      "original": string,
      "suggestion": string,
      "explanation": string,
      "position": { "start": number, "end": number }
    }
  ],
  "improved_text": string
}
Return only valid JSON. No markdown formatting.`

	userText := text
	if context != "" {
		userText = fmt.Sprintf("Context: %s\n\nText to analyze: %s", context, text)
	}

	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": systemPrompt,
			},
			{
				"role":    "user",
				"content": userText,
			},
		},
		"response_format": map[string]any{
			"type": "json_object",
		},
	}

	return callAI(url, reqBody, parseOpenAIResponse, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	})
}

func callAnthropicAI(text, context, apiKey, model string) (*AnalysisResult, error) {
	url := "https://api.anthropic.com/v1/messages"
	if model == "" {
		model = "claude-3-opus-20240229"
	}

	systemPrompt := `You are an expert grammar and style checker. Analyze the user's text.
Return a JSON object with this exact structure:
{
  "score": number (0-100),
  "summary": string,
  "stats": { "critical": number, "grammar": number, "style": number },
  "corrections": [
    {
      "type": "spelling" | "grammar" | "style" | "wordiness",
      "original": string,
      "suggestion": string,
      "explanation": string,
      "position": { "start": number, "end": number }
    }
  ],
  "improved_text": string
}
Return only valid JSON. No markdown formatting.`

	userText := text
	if context != "" {
		userText = fmt.Sprintf("Context: %s\n\nText to analyze: %s", context, text)
	}

	reqBody := map[string]any{
		"model":      model,
		"max_tokens": 4096,
		"system":     systemPrompt,
		"messages": []map[string]any{
			{
				"role":    "user",
				"content": userText,
			},
		},
	}

	return callAI(url, reqBody, parseAnthropicResponse, func(req *http.Request) {
		req.Header.Set("x-api-key", apiKey)
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("content-type", "application/json")
	})
}

func callOpenRouterAI(text, context, apiKey, model string) (*AnalysisResult, error) {
	if model == "" {
		return nil, fmt.Errorf("model name is required for OpenRouter")
	}

	url := "https://openrouter.ai/api/v1/chat/completions"

	systemPrompt := `You are an expert grammar and style checker. Analyze the user's text.
Return a JSON object with this exact structure:
{
  "score": number (0-100),
  "summary": string,
  "stats": { "critical": number, "grammar": number, "style": number },
  "corrections": [
    {
      "type": "spelling" | "grammar" | "style" | "wordiness",
      "original": string,
      "suggestion": string,
      "explanation": string,
      "position": { "start": number, "end": number }
    }
  ],
  "improved_text": string
}
Return only valid JSON. No markdown formatting.`

	userText := text
	if context != "" {
		userText = fmt.Sprintf("Context: %s\n\nText to analyze: %s", context, text)
	}

	reqBody := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": systemPrompt,
			},
			{
				"role":    "user",
				"content": userText,
			},
		},
		"response_format": map[string]any{
			"type": "json_object",
		},
	}

	return callAI(url, reqBody, parseOpenAIResponse, func(req *http.Request) {
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("HTTP-Referer", "http://localhost:8090")
		req.Header.Set("X-Title", "Grammar Checker")
	})
}

type responseParser func([]byte) (*AnalysisResult, error)
type requestModifier func(*http.Request)

func callAI(url string, reqBody map[string]any, parse responseParser, modifiers ...requestModifier) (*AnalysisResult, error) {
	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(jsonBody))
	if err != nil {
		return nil, err
	}

	req.Header.Set("Content-Type", "application/json")
	for _, mod := range modifiers {
		mod(req)
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("API error: %s", string(body))
	}

	return parse(body)
}

func parseGeminiResponse(body []byte) (*AnalysisResult, error) {
	var geminiResp struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &geminiResp); err != nil {
		return nil, err
	}
	if len(geminiResp.Candidates) == 0 || len(geminiResp.Candidates[0].Content.Parts) == 0 {
		return nil, fmt.Errorf("empty response from Gemini")
	}

	var analysis AnalysisResult
	if err := json.Unmarshal([]byte(geminiResp.Candidates[0].Content.Parts[0].Text), &analysis); err != nil {
		return nil, err
	}

	return &analysis, nil
}

func parseOpenAIResponse(body []byte) (*AnalysisResult, error) {
	var openaiResp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &openaiResp); err != nil {
		return nil, err
	}
	if len(openaiResp.Choices) == 0 {
		return nil, fmt.Errorf("empty response from OpenAI")
	}

	var analysis AnalysisResult
	if err := json.Unmarshal([]byte(openaiResp.Choices[0].Message.Content), &analysis); err != nil {
		return nil, err
	}

	return &analysis, nil
}

func parseAnthropicResponse(body []byte) (*AnalysisResult, error) {
	var anthropicResp struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &anthropicResp); err != nil {
		return nil, err
	}
	if len(anthropicResp.Content) == 0 {
		return nil, fmt.Errorf("empty response from Anthropic")
	}

	var analysis AnalysisResult
	if err := json.Unmarshal([]byte(anthropicResp.Content[0].Text), &analysis); err != nil {
		return nil, err
	}

	return &analysis, nil
}
