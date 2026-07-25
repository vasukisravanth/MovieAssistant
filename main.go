package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"text/template"

	_ "modernc.org/sqlite"

	"github.com/gocolly/colly/v2"
)

type GroqMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type GroqRequest struct {
	Model    string        `json:"model"`
	Messages []GroqMessage `json:"messages"`
}

type GroqResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

var db *sql.DB

const (
	RouteGeneralChat = "GENERAL"
	RouteMovieScrape = "MOVIE_SCRAPE"
	RouteOTTReleases = "OTT_RELEASES"
)

func main() {
	var err error

	db, err = sql.Open("sqlite", "./chat_history.db")

	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS history(
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT,
	role TEXT,
	content TEXT,
	timestamp DATETIME DEFAULT CURRENT_TIMESTAMP
	
	
	)`)

	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS idx_history_username ON history (username);`)

	if err != nil {
		log.Fatal(err)
	}

	http.HandleFunc("/", homeHandler)
	http.HandleFunc("/chat", chatHandler)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	fmt.Printf("Server starting at http://localhost:%s\n", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))

}

func homeHandler(w http.ResponseWriter, r *http.Request) {
	tmpl := `
	<!DOCTYPE html>
	<html>
	<head>
		<title>Go AI Movie Bot</title>
		<style>
			body { font-family: Arial, sans-serif; max-width: 600px; margin: 40px auto; padding: 20px; background-color: #f9f9f9; }
			#chatbox { height: 350px; border: 1px solid #ddd; background: #fff; overflow-y: scroll; padding: 15px; margin-bottom: 10px; border-radius: 5px; }
			input[type="text"] { width: 78%; padding: 10px; border: 1px solid #ccc; border-radius: 4px; margin-bottom: 5px; }
			button { padding: 10px; width: 18%; background: #007BFF; color: white; border: none; border-radius: 4px; cursor: pointer; }
			.user { color: #004085; background: #cce5ff; padding: 5px 10px; border-radius: 4px; margin: 5px 0; }
			.ai { color: #155724; background: #d4edda; padding: 5px 10px; border-radius: 4px; margin: 5px 0; }
		</style>
	</head>
	<body>
		<h2>🎬 Showcase: AI Movie Chatbot with Memory</h2>
		
		<!-- Added identifier input block -->
		<input type="text" id="usernameInput" placeholder="Enter your Username to load/start session..." style="width:96%">
		
		<div id="chatbox"></div>
		<input type="text" id="userInput" placeholder="Type a message or 'Scrape Inception'...">
		<button onclick="sendMessage()">Send</button>

		<script>
			async function sendMessage() {
				let userField = document.getElementById("usernameInput");
				let input = document.getElementById("userInput");
				let chatbox = document.getElementById("chatbox");
				
				let username = userField.value.trim();
				if(!username) {
					alert("Please provide a username first to manage your session history!");
					return;
				}
				if(!input.value.trim()) return;

				chatbox.innerHTML += "<div class='user'><b>" + username + ":</b> " + input.value + "</div>";
				chatbox.scrollTop = chatbox.scrollHeight;
				
				// Passing both message and username to Go backend
				let url = "/chat?msg=" + encodeURIComponent(input.value) + "&user=" + encodeURIComponent(username);
				let response = await fetch(url);
				let txt = await response.text();
				
				chatbox.innerHTML += "<div class='ai'><b>AI:</b> " + txt + "</div>";
				input.value = "";
				chatbox.scrollTop = chatbox.scrollHeight;
			}
		</script>
	</body>
	</html>`
	t, _ := template.New("webpage").Parse(tmpl)
	t.Execute(w, nil)
}

func queryGroq(messages []GroqMessage) string {
	apiKey := os.Getenv("GROQ_API_KEY")
	if apiKey == "" {
		return "Configuration error: Missing Groq API Key."
	}

	// Corrected endpoint with the structural trailing slash
	url := "https://api.groq.com/openai/v1/chat/completions"

	reqData := GroqRequest{
		Model:    "llama-3.1-8b-instant",
		Messages: messages,
	}

	reqBody, _ := json.Marshal(reqData)
	req, _ := http.NewRequest("POST", url, bytes.NewBuffer(reqBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return "Error contacting cloud AI systems."
	}
	defer resp.Body.Close()

	var groqResp GroqResponse
	err = json.NewDecoder(resp.Body).Decode(&groqResp)
	if err != nil {
		return "Error parsing JSON data package payload from server."
	}

	if len(groqResp.Choices) > 0 {
		return groqResp.Choices[0].Message.Content
	}

	return "AI was unable to generate a response."
}

func determineUserIntent(usermsg string) string {
	intentAnalyserPrompt := fmt.Sprintf(`Your task is to analyze the intent of user request.You have to reply with one word among the mentioned intents below.
	 -> If user want to search or asking for the details of a specifi movie,consider it as  : MOVIE_SCRAPE
	 -> If user asks for new ott releases,or asking for suggestion to watch/binge,consider it as : OTT_RELEASES
	 -> If user asks that to which movie this song/dialouge belongs to,consider it as : GENERAL

	 User query as : "%s"
	 Answer:

	`, usermsg)

	groqre := []GroqMessage{
		{
			Role:    "system",
			Content: "You are an advanced AI assistant routing coordinator. Your sole job is to classify the intent of the user's message into exactly one uppercase keyword.",
		},
		{
			Role:    "user",
			Content: intentAnalyserPrompt,
		},
	}

	intent := strings.TrimSpace(queryGroq(groqre))
	return intent

}

func scrapeMovie(title string) string {
	c := colly.NewCollector()
	var scrapedText []string

	c.OnHTML("span, a", func(e *colly.HTMLElement) {
		if len(scrapedText) < 5 && len(e.Text) > 15 {
			scrapedText = append(scrapedText, strings.TrimSpace(e.Text))
		}
	})

	searchURL := fmt.Sprintf("https://imdb.com", strings.ReplaceAll(title, " ", "%20"))
	c.Visit(searchURL)

	if len(scrapedText) == 0 {
		return "No matching web data located."
	}
	return strings.Join(scrapedText, " ")
}

func extractMovieTitleWithAI(userInput string) string {
	messages := []GroqMessage{
		{
			Role: "system",
			// Explicit instructions to prevent the AI from talking too much
			Content: "You are a precise data extraction assistant. Your ONLY job is to extract the exact movie title mentioned in the user's input. Respond with ONLY the movie title. Do not include any punctuation, greeting, or extra words. If no movie is mentioned, reply with an empty string.",
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("Extract the movie title from this input: \"%s\"", userInput),
		},
	}

	// Call Groq and clean up any whitespace or accidental newlines
	extractedTitle := strings.TrimSpace(queryGroq(messages))

	// Optional: strip trailing periods if the AI ignores instructions
	extractedTitle = strings.ReplaceAll(extractedTitle, ".", "")

	return extractedTitle
}

func scrapeOTTPage(url string) string {
	c := colly.NewCollector()

	// Create a slice to collect the scraped strings
	var releaseUpdates []string

	// Listener 1: Look for sections detailing "New movies" or "Top 10" layouts
	c.OnHTML("div.text-description, div.title-list-grid__item, h2, h3", func(e *colly.HTMLElement) {
		text := strings.TrimSpace(e.Text)

		// Filter out short text artifacts, footer boilerplate, or undefined tags
		if len(text) > 12 && !strings.Contains(text, "undefined") && !strings.Contains(text, "Privacy Policy") {
			// Limit to a reasonable text payload length so we don't breach AI context windows
			if len(releaseUpdates) < 30 {
				releaseUpdates = append(releaseUpdates, text)
			}
		}
	})

	// Optional: Spoof headers to prevent tracking servers from treating Colly as a bot
	// c.OnRequest(func(r *colly.Request) {
	// 	r.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36")
	// 	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	// })

	// Execute the scraper network call
	err := c.Visit(url)
	if err != nil {
		return fmt.Sprintf("Programmatic collection failed on tracking target: %v", err)
	}

	// Fallback check if the site changed its DOM architecture unexpectedly
	if len(releaseUpdates) == 0 {
		return "Scraper completed, but no relevant streaming updates matched the target CSS layout rule selectors."
	}

	// Join all text snippets into a single text block for Llama-3 to digest
	return strings.Join(releaseUpdates, " | ")
}

func chatHandler(w http.ResponseWriter, r *http.Request) {
	usermsg := r.URL.Query().Get("msg")
	username := r.URL.Query().Get("user")
	intent := determineUserIntent(usermsg)

	if username == "" {
		username = "anonymous"
	}

	var messages []GroqMessage
	messages = append(messages, GroqMessage{
		Role:    "system",
		Content: "You are a helpful and precise movie assistant chatbot. Answer the user conversationally and accurately using any provided context or your internal knowledge base.",
	})

	rows, err := db.Query("SELECT role,context FROM history WHERE username=? ORDER BY timestamp", username)
	if err == nil {
		for rows.Next() {
			var dbRole, content string
			rows.Scan(&dbRole, &content)

			// Map database role identifiers to standard OpenAI/Groq API definitions
			apiRole := "user"
			if dbRole == "AI" {
				apiRole = "assistant"
			}
			messages = append(messages, GroqMessage{Role: apiRole, Content: content})
		}
		rows.Close()
	}

	switch intent {
	case RouteMovieScrape:
		movieKeyword := extractMovieTitleWithAI(usermsg)
		scrapedData := scrapeMovie(movieKeyword)

		// We pass the scraped data as a contextual instruction line right before the user message
		contextText := fmt.Sprintf("System Context: Raw movie text found on web: '%s'. Use this context to answer the user query accurately.", scrapedData)
		messages = append(messages, GroqMessage{Role: "user", Content: contextText})
		messages = append(messages, GroqMessage{Role: "user", Content: usermsg})

	case RouteOTTReleases:
		scrapedData := scrapeOTTPage("https://www.justwatch.com")

		contextText := fmt.Sprintf("System Context: Here are the raw tracking results from streaming providers: '%s'. Use this to tell the user what is new on OTT.", scrapedData)
		messages = append(messages, GroqMessage{Role: "user", Content: contextText})
		messages = append(messages, GroqMessage{Role: "user", Content: usermsg})

	case RouteGeneralChat:
		// No scraping needed. Just append the current message to the historical array.
		messages = append(messages, GroqMessage{Role: "user", Content: usermsg})
	}

	// 5. Submit the cumulative message chain (History + Context + Current Message) to Groq
	aiResponse := queryGroq(messages)

	// 6. Persist the current transaction back to SQLite
	_, _ = db.Exec("INSERT INTO history (username, role, content) VALUES (?, 'User', ?)", username, usermsg)
	_, _ = db.Exec("INSERT INTO history (username, role, content) VALUES (?, 'AI', ?)", username, aiResponse)

	// 7. Write the output back to your frontend
	w.Write([]byte(aiResponse))

}
