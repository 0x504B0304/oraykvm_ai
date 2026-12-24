// Local-only Responses fixture for the short-lived ARM integration test.
// No outbound connections or real credentials; never installed by a2d.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"log"
	"net/http"
	"strings"
	"time"
)

func review(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model, Instructions string
		Stream              bool
		Store               *bool
		Input               []struct {
			Content []struct {
				Type  string
				Image string `json:"image_url"`
			}
		}
	}
	if r.Method != "POST" || r.URL.Path != "/responses" || r.Header.Get("Authorization") != "Bearer synthetic-test" ||
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 610<<10)).Decode(&body) != nil ||
		body.Model != "offline-test" || !body.Stream || body.Store == nil || *body.Store ||
		len(body.Input) != 1 || len(body.Input[0].Content) != 2 || body.Input[0].Content[1].Type != "input_image" {
		w.WriteHeader(400)
		return
	}
	raw, ok := strings.CutPrefix(body.Input[0].Content[1].Image, "data:image/jpeg;base64,")
	data, err := base64.StdEncoding.DecodeString(raw)
	cfg, e := jpeg.DecodeConfig(bytes.NewReader(data))
	if !ok || err != nil || e != nil || cfg.Width < 650 || cfg.Width > 660 || cfg.Height < 435 || cfg.Height > 445 {
		w.WriteHeader(422)
		return
	}
	pic, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		w.WriteHeader(422)
		return
	}
	// Sample the left margin of each synthetic button, avoiding glyphs.
	selected := 0
	for i := 0; i < 9; i++ {
		red, green, _, _ := pic.At(55+(i%3)*211, 80+(i/3)*140).RGBA()
		if red < 80*257 && green > 80*257 {
			if selected != 0 {
				w.WriteHeader(422)
				return
			}
			selected = i + 1
		}
	}
	if selected == 0 {
		w.WriteHeader(422)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	answer := fmt.Sprintf(`{"type":"finish","note":"%d"}`, selected)
	if strings.Contains(body.Instructions, "supervised visual operator") {
		answer = fmt.Sprintf(`{"type":"click","x":%d,"y":%d,"note":"button %d"}`, 115+(selected-1)%3*211, 80+(selected-1)/3*140, selected)
	} else if !strings.Contains(body.Instructions, "one frozen image") {
		w.WriteHeader(422)
		return
	}
	fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", answer)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n")
}

func main() {
	server := http.Server{Addr: "127.0.0.1:18444", Handler: http.HandlerFunc(review), ReadTimeout: 3 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 5 * time.Second}
	time.AfterFunc(30*time.Second, func() { server.Close() })
	if err := server.ListenAndServeTLS("test.pem", "test.key"); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
