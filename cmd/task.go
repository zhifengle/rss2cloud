package cmd

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/deadblue/elevengo"
	"github.com/rivo/uniseg"
	"github.com/spf13/cobra"
)

type taskItemJSON struct {
	InfoHash   string  `json:"info_hash"`
	Name       string  `json:"name"`
	Size       int64   `json:"size"`
	Status     int     `json:"status"`
	StatusText string  `json:"status_text"`
	Percent    float64 `json:"percent"`
	URL        string  `json:"url"`
	FileID     string  `json:"file_id,omitempty"`
}

func toTaskItemJSON(t elevengo.OfflineTask) taskItemJSON {
	return taskItemJSON{
		InfoHash:   t.InfoHash,
		Name:       t.Name,
		Size:       t.Size,
		Status:     t.Status,
		StatusText: offlineStatusText(&t),
		Percent:    t.Percent,
		URL:        t.Url,
		FileID:     t.FileId,
	}
}

func validateTaskStatus(status string) error {
	switch status {
	case "", "all", "done", "failed", "running":
		return nil
	default:
		return newCLIError(ExitInvalidArgs, "INVALID_ARGS", fmt.Sprintf("invalid --status %q: must be one of all|done|failed|running", status), nil)
	}
}

var (
	taskLimit           int
	taskStatus          string
	taskFullName        bool
	taskDeleteFiles     bool
	taskDeleteYes       bool
	taskClearType       string
	taskClearDryRun     bool
	taskClearYes        bool
)

const taskNameWidth = 48

var taskNameTagPattern = regexp.MustCompile(`[\[【]([^\]】]+)[\]】]`)
var taskResolutionTagPattern = regexp.MustCompile(`^(360|480|540|720|1080|1440|2160|4320)p$`)

var compactTaskNameTags = map[string]bool{
	"4k": true, "8k": true, "uhd": true, "fhd": true, "hd": true,
	"baha": true, "bahamut": true, "bglobal": true, "bilibili": true,
	"cr": true, "crunchyroll": true, "netflix": true, "nf": true,
	"web": true, "webdl": true, "webrip": true, "bluray": true,
	"bdrip": true, "bd": true, "hdtv": true,
	"avc": true, "hevc": true, "h264": true, "h265": true,
	"x264": true, "x265": true, "aac": true, "flac": true,
	"10bit": true, "8bit": true,
}

func runTaskList(cmd *cobra.Command) error {
	if err := validateTaskStatus(taskStatus); err != nil {
		return err
	}
	if _, err := initAgent(cmd); err != nil {
		return err
	}
	tasks, total, truncated, err := pAgent.ListOfflineTasksWithMeta(taskLimit, func(t *elevengo.OfflineTask) bool {
		return offlineTaskMatchesStatus(t, taskStatus)
	})
	if err != nil {
		return err
	}
	if globalJSON {
		items := make([]taskItemJSON, len(tasks))
		for i := range tasks {
			items[i] = toTaskItemJSON(tasks[i])
		}
		writeJSONSuccess(cmd, map[string]any{
			"count":     len(items),
			"total":     total,
			"truncated": truncated,
			"items":     items,
		})
		return nil
	}
	if len(tasks) == 0 {
		fmt.Fprintln(outWriter(), "no offline tasks")
		return nil
	}
	printOfflineTasks(outWriter(), tasks, taskFullName)
	return nil
}

func parseTaskClearType(raw string) (flag int, destructive bool, err error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done":
		return 0, false, nil
	case "all":
		return 1, false, nil
	case "failed":
		return 2, false, nil
	case "running":
		return 3, false, nil
	case "done-and-delete":
		return 4, true, nil
	case "all-and-delete":
		return 5, true, nil
	default:
		return 0, false, newCLIError(ExitInvalidArgs, "INVALID_ARGS",
			fmt.Sprintf("invalid --type %q: must be one of done|all|failed|running|done-and-delete|all-and-delete", raw), nil)
	}
}

var taskCmd = &cobra.Command{
	Use:   "task",
	Short: "Manage live offline download tasks from 115",
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runTaskList(cmd)
	},
}

var taskListCmd = &cobra.Command{
	Use:   "list",
	Short: "List live offline download tasks from 115",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return runTaskList(cmd)
	},
}

var taskDeleteCmd = &cobra.Command{
	Use:   "delete <hash...>",
	Short: "Delete offline tasks by info hash",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if taskDeleteFiles && !taskDeleteYes && isNonInteractive(cmd) {
			return newCLIError(ExitInvalidArgs, "CONFIRMATION_REQUIRED", "--delete-files requires --yes in non-interactive mode", nil)
		}
		if _, err := initAgent(cmd); err != nil {
			return err
		}
		if err := pAgent.OfflineDelete(args, taskDeleteFiles); err != nil {
			return err
		}
		data := map[string]any{
			"deleted_hashes": args,
			"count":          len(args),
			"delete_files":   taskDeleteFiles,
		}
		if globalJSON {
			writeJSONSuccess(cmd, data)
			return nil
		}
		fmt.Fprintf(outWriter(), "deleted %d offline task(s)\n", len(args))
		return nil
	},
}

var taskClearCmd = &cobra.Command{
	Use:   "clear",
	Short: "Clear offline tasks by named type",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		flag, destructive, err := parseTaskClearType(taskClearType)
		if err != nil {
			return err
		}
		if destructive && !taskClearYes && !taskClearDryRun && isNonInteractive(cmd) {
			return newCLIError(ExitInvalidArgs, "CONFIRMATION_REQUIRED", fmt.Sprintf("task clear --type %s requires --yes in non-interactive mode", taskClearType), nil)
		}
		if taskClearDryRun {
			data := map[string]any{
				"dry_run":     true,
				"type":        strings.ToLower(strings.TrimSpace(taskClearType)),
				"destructive": destructive,
			}
			if globalJSON {
				writeJSONSuccess(cmd, data)
			} else {
				fmt.Fprintf(outWriter(), "dry-run: would clear offline tasks type=%s (destructive=%v)\n", data["type"], destructive)
			}
			return nil
		}
		if _, err := initAgent(cmd); err != nil {
			return err
		}
		if err := pAgent.OfflineClear(flag); err != nil {
			return err
		}
		data := map[string]any{
			"dry_run":     false,
			"type":        strings.ToLower(strings.TrimSpace(taskClearType)),
			"destructive": destructive,
		}
		if globalJSON {
			writeJSONSuccess(cmd, data)
			return nil
		}
		fmt.Fprintf(outWriter(), "cleared offline tasks type=%s\n", data["type"])
		return nil
	},
}

func init() {
	taskCmd.Flags().IntVarP(&taskLimit, "limit", "n", 50, "number of tasks")
	taskCmd.Flags().StringVarP(&taskStatus, "status", "s", "all", "filter: all|done|failed|running")
	taskCmd.Flags().BoolVar(&taskFullName, "full-name", false, "show the original task name without tag removal or truncation")

	taskListCmd.Flags().IntVarP(&taskLimit, "limit", "n", 50, "number of tasks")
	taskListCmd.Flags().StringVarP(&taskStatus, "status", "s", "all", "filter: all|done|failed|running")
	taskListCmd.Flags().BoolVar(&taskFullName, "full-name", false, "show the original task name without tag removal or truncation")

	taskDeleteCmd.Flags().BoolVar(&taskDeleteFiles, "delete-files", false, "also delete downloaded cloud files")
	taskDeleteCmd.Flags().BoolVar(&taskDeleteYes, "yes", false, "confirm destructive deletion in non-interactive mode")

	taskClearCmd.Flags().StringVar(&taskClearType, "type", "", "clear type: done|all|failed|running|done-and-delete|all-and-delete")
	taskClearCmd.Flags().BoolVar(&taskClearDryRun, "dry-run", false, "preview without clearing tasks")
	taskClearCmd.Flags().BoolVar(&taskClearYes, "yes", false, "confirm destructive *-and-delete clear in non-interactive mode")

	taskCmd.AddCommand(taskListCmd, taskDeleteCmd, taskClearCmd)
	rootCmd.AddCommand(taskCmd)
}

func printOfflineTasks(out io.Writer, tasks []elevengo.OfflineTask, fullName bool) {
	nameWidth := taskNameWidth
	names := make([]string, len(tasks))
	for i := range tasks {
		name := tasks[i].Name
		if !fullName {
			name = compactTaskName(name)
			name = truncateDisplayWidth(name, taskNameWidth)
		} else if width := uniseg.StringWidth(name); width > nameWidth {
			nameWidth = width
		}
		names[i] = name
	}

	fmt.Fprintf(out, "%s  %10s  %-7s  %7s\n", padDisplayWidth("NAME", nameWidth), "SIZE", "STATUS", "PERCENT")
	for i := range tasks {
		t := &tasks[i]
		fmt.Fprintf(out, "%s  %10s  %-7s  %7s\n",
			padDisplayWidth(names[i], nameWidth), formatSize(t.Size), offlineStatusText(t), formatPercent(t.Percent))
	}
}

func compactTaskName(name string) string {
	name = taskNameTagPattern.ReplaceAllStringFunc(name, func(tag string) string {
		parts := taskNameTagPattern.FindStringSubmatch(tag)
		if len(parts) != 2 || !isCompactTaskNameTag(parts[1]) {
			return tag
		}
		return ""
	})
	return strings.Join(strings.Fields(name), " ")
}

func isCompactTaskNameTag(tag string) bool {
	normalized := strings.ToLower(tag)
	normalized = strings.NewReplacer(" ", "", "-", "", "_", "", ".", "").Replace(normalized)
	if compactTaskNameTags[normalized] {
		return true
	}
	return taskResolutionTagPattern.MatchString(normalized)
}

func truncateDisplayWidth(s string, maxWidth int) string {
	if maxWidth <= 0 || uniseg.StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth <= 3 {
		return strings.Repeat(".", maxWidth)
	}

	remainingWidth := maxWidth - 3
	var result strings.Builder
	state := -1
	for len(s) > 0 {
		cluster, rest, width, newState := uniseg.FirstGraphemeClusterInString(s, state)
		if width > remainingWidth {
			break
		}
		result.WriteString(cluster)
		remainingWidth -= width
		s = rest
		state = newState
	}
	return result.String() + "..."
}

func padDisplayWidth(s string, width int) string {
	padding := width - uniseg.StringWidth(s)
	if padding <= 0 {
		return s
	}
	return s + strings.Repeat(" ", padding)
}

// filterOfflineTasks keeps tasks matching the requested status.
func filterOfflineTasks(tasks []elevengo.OfflineTask, status string) []elevengo.OfflineTask {
	var out []elevengo.OfflineTask
	for i := range tasks {
		t := tasks[i]
		if offlineTaskMatchesStatus(&t, status) {
			out = append(out, t)
		}
	}
	return out
}

func offlineTaskMatchesStatus(t *elevengo.OfflineTask, status string) bool {
	switch status {
	case "", "all":
		return true
	case "done":
		return t.IsDone()
	case "failed":
		return t.IsFailed()
	case "running":
		return t.IsRunning()
	default:
		return false
	}
}

func offlineStatusText(t *elevengo.OfflineTask) string {
	switch {
	case t.IsDone():
		return "Done"
	case t.IsFailed():
		return "Failed"
	case t.IsRunning():
		return "Running"
	default:
		return "Unknown"
	}
}

// formatSize renders a byte count as a human-readable string (e.g. 1.2 GB).
func formatSize(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func formatPercent(percent float64) string {
	return fmt.Sprintf("%.0f%%", percent)
}
