package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/go-github/v60/github"
	"golang.org/x/oauth2"
)

const (
	HF_API_URL         = "https://api-inference.huggingface.co/models/Hypernova823/GitMessage"
	CHAR_LIMIT         = 15000
	CHUNK_SIZE         = 2000
	HF_TIMEOUT_SECONDS = 90
)

type HFRequest struct {
	Inputs     string       `json:"inputs"`
	Parameters HFParameters `json:"parameters"`
}

type HFParameters struct {
	MaxNewTokens      int     `json:"max_new_tokens"`
	Temperature       float64 `json:"temperature"`
	RepetitionPenalty float64 `json:"repetition_penalty"`
}

type HFResponse []struct {
	GeneratedText string `json:"generated_text"`
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/webhook", handleWebhook)
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	server := &http.Server{
		Addr:    ":" + port,
		Handler: mux,
	}

	// Graceful shutdown channel
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("🚀 GitMessage Webhook Listening on port %s...", port)
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Critical server error: %v", err)
		}
	}()

	<-stop
	log.Println("🛑 Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("✅ Server gracefully stopped")
}

func handleWebhook(w http.ResponseWriter, r *http.Request) {
	secret := os.Getenv("GITHUB_WEBHOOK_SECRET")
	if secret == "" {
		log.Println("⚠️ GITHUB_WEBHOOK_SECRET not set")
	}

	payload, err := github.ValidatePayload(r, []byte(secret))
	if err != nil {
		http.Error(w, "Invalid payload", http.StatusUnauthorized)
		return
	}

	event, err := github.ParseWebHook(github.WebHookType(r), payload)
	if err != nil {
		http.Error(w, "Could not parse webhook", http.StatusBadRequest)
		return
	}

	switch e := event.(type) {
	case *github.PullRequestEvent:
		if *e.Action == "opened" || *e.Action == "synchronize" {
			log.Printf("📦 Processing PR #%d: %s/%s", *e.PullRequest.Number, *e.Repo.Owner.Login, *e.Repo.Name)
			go processPR(e)
		}
	}

	w.WriteHeader(http.StatusAccepted)
}

func processPR(e *github.PullRequestEvent) {
	ctx := context.Background()
	ghToken := os.Getenv("GITHUB_TOKEN")
	if ghToken == "" {
		log.Println("❌ GITHUB_TOKEN not set")
		return
	}

	ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: ghToken})
	tc := oauth2.NewClient(ctx, ts)
	client := github.NewClient(tc)

	owner := *e.Repo.Owner.Login
	repoName := *e.Repo.Name
	prNumber := *e.PullRequest.Number

	// 1. Fetch Diff
	diff, _, err := client.PullRequests.GetRaw(ctx, owner, repoName, prNumber, github.RawOptions{Type: github.Diff})
	if err != nil {
		log.Printf("Error fetching diff for PR #%d: %v", prNumber, err)
		return
	}


	// 2. Circuit Breaker & Filter
	diffText := string(diff)
	re := regexp.MustCompile(`(?m)^diff --git a/(.*?) b/.*?$`)
	matches := re.FindAllStringSubmatch(diffText, -1)
	
	changedFiles := []string{}
	
	for _, match := range matches {

		filename := match[1]
		if strings.Contains(filename, "lock") || strings.HasSuffix(filename, ".svg") || strings.Contains(filename, ".min.") {
			continue
		}
		changedFiles = append(changedFiles, filename)
	}

	if len(diffText) > CHAR_LIMIT {
		log.Printf("⚠️ Circuit breaker triggered for PR #%d (diff size: %d chars)", prNumber, len(diffText))
		diffText = "Changed files:\n" + strings.Join(changedFiles, "\n")
	}

	// 3. Semantic Chunking
	chunks := []string{}
	if len(diffText) > CHAR_LIMIT {
		chunks = append(chunks, diffText)
	} else {
		parts := strings.Split(diffText, "diff --git")
		currentChunk := ""
		for _, part := range parts {
			if strings.TrimSpace(part) == "" {
				continue
			}
			partWithPrefix := "diff --git" + part
			if len(currentChunk)+len(partWithPrefix) > CHUNK_SIZE && len(currentChunk) > 0 {
				chunks = append(chunks, currentChunk)
				currentChunk = partWithPrefix
			} else {
				currentChunk += partWithPrefix
			}
		}
		if currentChunk != "" {
			chunks = append(chunks, currentChunk)
		}
	}

	// 4. API Pipeline (Map) - Concurrent
	summaries := make([]string, len(chunks))
	var wg sync.WaitGroup
	for i, chunk := range chunks {
		wg.Add(1)
		go func(idx int, content string) {
			defer wg.Done()
			summary, err := callHF(fmt.Sprintf("Summarize the following git diff in bullet points:\n\n%s", content))
			if err != nil {
				log.Printf("HF Error (Map): %v", err)
				summaries[idx] = "Error summarizing chunk."
			} else {
				summaries[idx] = summary
			}
		}(i, chunk)
	}
	wg.Wait()

	// 5. API Pipeline (Reduce)
	combined := strings.Join(summaries, "\n")
	title, err := callHF(fmt.Sprintf("Based on these bullet points, write a comprehensive Pull Request title:\n\n%s", combined))
	if err != nil {
		log.Printf("HF Error (Reduce Title): %v", err)
		return
	}
	
	description, err := callHF(fmt.Sprintf("Based on these bullet points, write a brief architectural summary body for the PR:\n\n%s", combined))
	if err != nil {
		log.Printf("HF Error (Reduce Desc): %v", err)
		return
	}

	// 6. GitHub Mutation
	newPR := &github.PullRequest{
		Title: &title,
		Body:  &description,
	}
	_, _, err = client.PullRequests.Edit(ctx, owner, repoName, prNumber, newPR)
	if err != nil {
		log.Printf("Error updating PR #%d: %v", prNumber, err)
	} else {
		log.Printf("✅ Updated PR #%d: %s", prNumber, title)
	}
}

func callHF(prompt string) (string, error) {
	token := os.Getenv("HUGGINGFACE_TOKEN")
	if token == "" {
		return "", fmt.Errorf("HUGGINGFACE_TOKEN not set")
	}

	reqBody := HFRequest{
		Inputs: prompt,
		Parameters: HFParameters{
			MaxNewTokens:      40,
			Temperature:       0.1,
			RepetitionPenalty: 1.15,
		},
	}

	jsonData, _ := json.Marshal(reqBody)
	req, _ := http.NewRequest("POST", HF_API_URL, bytes.NewBuffer(jsonData))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: time.Duration(HF_TIMEOUT_SECONDS) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("HF API error %d: %s", resp.StatusCode, string(body))
	}

	var hfResp HFResponse
	if err := json.NewDecoder(resp.Body).Decode(&hfResp); err != nil {
		return "", err
	}

	if len(hfResp) > 0 {
		return strings.TrimSpace(hfResp[0].GeneratedText), nil
	}
	return "", fmt.Errorf("empty response from HF")
}

