package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"

	"github.com/cogniloom/dayguild/internal/codex"
)

var executionUsage = errors.New("Use execution approve-for-me [1-4], execution sources OWNER/REPO ..., execution source LABEL FOLDER, execution remove-source LABEL, execution bind PROJECT_ID FOLDER, execution unbind PROJECT_ID, execution autonomy on|off, execution isolation on|off, execution verify KEY VERSION MANIFEST.json, execution supply KEY VERSION MANIFEST.json, execution publish PROJECT_ID HTTPS_ORIGIN [ABSOLUTE_PACKAGER] [--source], execution unpublish PROJECT_ID, execution status, or execution off")

func submitExecutionEvidence(ctx context.Context, w codex.Worker, action string, args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("Use execution %s KEY VERSION MANIFEST.json", action)
	}
	version, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || version < 1 {
		return errors.New("Use a positive record version")
	}
	if err := loadExecution(&w); err != nil {
		return err
	}
	submit, label := w.VerifyEvidence, "Verification"
	if action == "supply" {
		submit, label = w.SupplyEvidence, "Source evidence"
	}
	state, err := submit(ctx, args[0], version, args[2])
	if err != nil {
		return err
	}
	fmt.Println(label, state)
	return nil
}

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
	x.Projects = maps.Clone(x.Projects)
	x.Sources = maps.Clone(x.Sources)
	x.Publishers = maps.Clone(x.Publishers)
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
	case args[0] == "publish" && len(args) >= 3 && len(args) <= 5:
		source := args[len(args)-1] == "--source"
		if source {
			args = args[:len(args)-1]
		}
		if len(args) < 3 || len(args) > 4 {
			return executionUsage
		}
		packager := ""
		if len(args) == 4 {
			packager = args[3]
		}
		pub, err := codex.NewResultPublisher(args[2], packager, source)
		if err != nil {
			return err
		}
		if x.Publishers == nil {
			x.Publishers = map[string]codex.ResultPublisher{}
		}
		x.Publishers[args[1]] = pub
	case args[0] == "unpublish" && len(args) == 2:
		if _, ok := x.Publishers[args[1]]; !ok {
			return errors.New("No result publisher for this project")
		}
		delete(x.Publishers, args[1])
	case args[0] == "isolation" && len(args) == 2 && (args[1] == "on" || args[1] == "off"):
		x.Isolated = args[1] == "on"
	case args[0] == "autonomy" && len(args) == 2 && (args[1] == "on" || args[1] == "off"):
		x.Autonomy = args[1] == "on"
	case args[0] == "source" && len(args) == 3 || args[0] == "sources" && len(args) >= 2:
		if x.Sources == nil {
			x.Sources = map[string]string{}
		}
		if args[0] == "source" {
			if err := addCheckout(&x, args[1], args[2]); err != nil {
				return err
			}
		} else if err := cloneSources(&x, args[1:]); err != nil {
			return err
		}
	case args[0] == "remove-source" && len(args) == 2:
		if _, ok := x.Sources[args[1]]; !ok {
			return errors.New("Unknown source label")
		}
		delete(x.Sources, args[1])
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
	if len(b) > 256<<10 {
		return errors.New("Too many local workspace settings")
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
	fmt.Printf("Per-issue isolation for linked Git checkouts: %t\n", x.Isolated)
	if x.Isolated {
		fmt.Println("Each issue keeps a private copy of the clean local HEAD. Changes stay in that copy until you merge them.")
	}
	for id, pub := range x.Publishers {
		fmt.Printf("  Project %s publishes declared review files to %s · playable builds %t · source and diffs %t\n", id, pub.Origin, pub.Packager != "", pub.Source)
	}
	for name, path := range x.Sources {
		fmt.Printf("  Available in Project workspaces: %s  %s\n", name, path)
	}
	for id, path := range x.Projects {
		fmt.Printf("  %s  %s\n", id, path)
	}
}
