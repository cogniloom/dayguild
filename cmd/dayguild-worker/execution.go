package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/cogniloom/dayguild/internal/codex"
)

var executionUsage = errors.New("Use execution approve-for-me [1-4], execution bind PROJECT_ID FOLDER, execution unbind PROJECT_ID, execution autonomy on|off, execution status, or execution off")

// Local execution authority belongs to this pairing only. New pairings,
// hosted claims and remote project text cannot enroll a computer.
func executionPath(w codex.Worker) string {
	return filepath.Join(filepath.Dir(w.State), "execution.json")
}

func loadExecution(w *codex.Worker) error {
	path := executionPath(*w)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > 256<<10 || !privatePath(path, st) {
		return errors.New("Invalid private execution settings")
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &w.Execution) != nil {
		return errors.New("Cannot read local execution settings")
	}
	return nil
}

func executionIdentity(x codex.Execution) string {
	if x.Mode == "" {
		return ""
	}
	data, _ := json.Marshal(x)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func configureExecution(w *codex.Worker, args []string) error {
	if len(args) == 0 {
		return executionUsage
	}
	x := w.Execution
	switch {
	case args[0] == "off" && len(args) == 1:
		x = codex.Execution{}
	case args[0] == "approve-for-me" && len(args) <= 2:
		count := 4
		if len(args) == 2 {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 || n > codex.MaxParallelism {
				return executionUsage
			}
			count = n
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		root := filepath.Join(home, "Dayguild", filepath.Base(filepath.Dir(w.State)))
		if err := privateDirectory(root); err != nil {
			return err
		}
		if st, err := os.Lstat(root); err != nil || !st.IsDir() || !privatePath(root, st) {
			return errors.New("Use a private Dayguild project directory")
		}
		if x.Mode == "" {
			x.Autonomy = true
		}
		x.Root, x.Mode, x.Parallel = root, "auto_review", count
	case x.Mode != "auto_review":
		return errors.New("Enable execution with approve-for-me first")
	case args[0] == "autonomy" && len(args) == 2 && (args[1] == "on" || args[1] == "off"):
		x.Autonomy = args[1] == "on"
	case args[0] == "bind" && len(args) == 3:
		path, err := filepath.Abs(args[2])
		if err != nil {
			return err
		}
		path, err = filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		if x.Projects == nil {
			x.Projects = map[string]string{}
		}
		x.Projects[args[1]] = path
	case args[0] == "unbind" && len(args) == 2:
		delete(x.Projects, args[1])
	default:
		return executionUsage
	}
	candidate := *w
	candidate.Execution = x
	candidate.Project = project()
	if err := candidate.ValidateExecution(); err != nil {
		return err
	}
	b, err := json.Marshal(x)
	if err != nil {
		return err
	}
	if err := writePrivate(executionPath(*w), b); err != nil {
		return err
	}
	w.Execution = x
	return nil
}

func executionStatus(x codex.Execution) {
	if x.Mode == "" {
		fmt.Println("Task execution is off. Assignments use supplied context.")
		return
	}
	fmt.Printf("Approve for me · up to %d simultaneous runs · Dawn and independent QA enabled %t\nProject workspaces under %s\n", x.Parallel, x.Autonomy, x.Root)
	for id, path := range x.Projects {
		fmt.Printf("  %s  %s\n", id, path)
	}
}
