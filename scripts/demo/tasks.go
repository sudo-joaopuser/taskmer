package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type step struct {
	Name     string `json:"name"`
	About    string `json:"description,omitempty"`
	Run      string `json:"run"`
	Progress string `json:"progress,omitempty"`
}

// others are the tasks that someone who uses Taskmer every day could have. They
// only make the lists look real: none of them does anything.
var others = []struct {
	name, about string
	steps       []step
}{
	{"backup-database", "Saves the database every night and keeps the last 30", steps("Dump", "Compress", "Encrypt", "Upload", "Clean old ones")},
	{"renew-certificates", "Renews the HTTPS certificates of every site", steps("Check dates", "Renew", "Reload server")},
	{"sync-photos", "Copies new photos from the phone to the home server", []step{
		{Name: "Find new ones", Run: "echo '1,284 new photos'"},
		{Name: "Copy", About: "1,284 photos, 9.6 GB", Run: "for i in $(seq 31 99); do echo \"$i% IMG_20$((i + 1200)).jpg\"; sleep 4; done", Progress: "(\\d+)%"},
		{Name: "Make thumbnails", Run: "true"},
	}},
	{"train-model", "Trains the image classifier and keeps the best result", steps("Prepare data", "Train", "Evaluate", "Save")},
	{"transcode-videos", "Converts recordings to a smaller format", steps("Scan", "Convert", "Compare quality", "Replace")},
	{"update-servers", "Updates the 6 servers, one at a time", steps("Snapshot", "Update", "Restart", "Health check")},
	{"weekly-report", "Collects the numbers of the week and sends the report", steps("Collect", "Draw charts", "Write PDF", "Send")},
}

func steps(names ...string) []step {
	out := make([]step, len(names))
	for i, n := range names {
		out[i] = step{Name: n, Run: "true"}
	}
	return out
}

// addOthers puts them in the home folder of the demo, with one already running.
func addOthers() error {
	for _, t := range others {
		b, err := json.MarshalIndent(map[string]any{"version": 1, "name": t.name, "description": t.about, "steps": t.steps}, "", "  ")
		if err != nil {
			return err
		}
		dir := filepath.Join(home, ".taskmer", "tasks", t.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "task-init.json"), b, 0o644); err != nil {
			return err
		}
	}
	_, err := taskmer("run", "--detach", "sync-photos")
	return err
}
