package cmd

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/rivo/uniseg"
	"github.com/spf13/cobra"
	"github.com/zhifengle/rss2cloud/config"
	"github.com/zhifengle/rss2cloud/store"
)

type historyItemJSON struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	ConfigName string `json:"config_name,omitempty"`
	ConfigURL  string `json:"config_url,omitempty"`
	CreatedAt  string `json:"created_at"`
	TaskHash   string `json:"task_hash,omitempty"`
}

func toHistoryItemJSON(h store.HistoryItem) historyItemJSON {
	return historyItemJSON{
		ID:         h.ID,
		Title:      h.Title,
		ConfigName: h.ConfigName,
		ConfigURL:  h.ConfigUrl,
		CreatedAt:  h.CreatedAt.Format(time.RFC3339),
		TaskHash:   h.TaskHash,
	}
}

var (
	historyLimit    int
	historyName     string
	historyQuery    string
	historyFullName bool
)

const historyFeedWidth = 16

var historyCmd = &cobra.Command{
	Use:   "history",
	Short: "List offline submission history from the local database",
	RunE: func(cmd *cobra.Command, args []string) error {
		if historyLimit < 0 {
			return newCLIError(ExitInvalidArgs, "INVALID_ARGS", "--limit must be >= 0", nil)
		}
		cliParams := buildCLIParams(cmd)
		cfg, _, err := config.LoadWithOptions(cliParams, config.LoadOptions{})
		if err != nil {
			return newCLIError(ExitInvalidArgs, "CONFIG_ERROR", err.Error(), err)
		}
		if _, statErr := os.Stat(cfg.Database.Path); statErr != nil {
			if os.IsNotExist(statErr) {
				if globalJSON {
					writeJSONSuccess(cmd, map[string]any{
						"count":     0,
						"total":     0,
						"truncated": false,
						"items":     []historyItemJSON{},
					})
					return nil
				}
				fmt.Fprintln(outWriter(), "no history records")
				return nil
			}
			return newCLIError(ExitGeneralError, "PROVIDER_FAILURE", statErr.Error(), statErr)
		}
		st, err := store.NewWithPath(cfg.Database.Path)
		if err != nil {
			return newCLIError(ExitGeneralError, "PROVIDER_FAILURE", err.Error(), err)
		}
		defer st.Close()

		items, total, truncated, err := st.ListHistoryWithFilter(historyLimit, historyName, historyQuery)
		if err != nil {
			return err
		}
		if globalJSON {
			out := make([]historyItemJSON, len(items))
			for i := range items {
				out[i] = toHistoryItemJSON(items[i])
			}
			writeJSONSuccess(cmd, map[string]any{
				"count":     len(out),
				"total":     total,
				"truncated": truncated,
				"items":     out,
			})
			return nil
		}
		if len(items) == 0 {
			fmt.Fprintln(outWriter(), "no history records")
			return nil
		}
		printHistoryItems(outWriter(), items, historyFullName)
		return nil
	},
}

func init() {
	historyCmd.Flags().IntVarP(&historyLimit, "limit", "n", 20, "number of records (most recent first)")
	historyCmd.Flags().StringVar(&historyName, "name", "", "filter by RSS feed config name")
	historyCmd.Flags().StringVar(&historyQuery, "query", "", "filter by title keyword (case-insensitive substring)")
	historyCmd.Flags().BoolVar(&historyFullName, "full-name", false, "show the original title without tag removal or truncation")
	rootCmd.AddCommand(historyCmd)
}

func printHistoryItems(out io.Writer, items []store.HistoryItem, fullName bool) {
	idWidth := len("ID")
	titleWidth := taskNameWidth
	titles := make([]string, len(items))
	feeds := make([]string, len(items))
	for i := range items {
		if width := len(strconv.FormatInt(items[i].ID, 10)); width > idWidth {
			idWidth = width
		}
		title := items[i].Title
		if !fullName {
			title = compactTaskName(title)
			title = truncateDisplayWidth(title, taskNameWidth)
		} else if width := uniseg.StringWidth(title); width > titleWidth {
			titleWidth = width
		}
		titles[i] = title
		feeds[i] = truncateDisplayWidth(items[i].ConfigName, historyFeedWidth)
	}

	fmt.Fprintf(out, "%*s  %s  %s  %-19s  %s\n",
		idWidth, "ID", padDisplayWidth("TITLE", titleWidth),
		padDisplayWidth("FEED", historyFeedWidth), "CREATED", "HASH")
	for i := range items {
		fmt.Fprintf(out, "%*d  %s  %s  %-19s  %s\n",
			idWidth, items[i].ID, padDisplayWidth(titles[i], titleWidth),
			padDisplayWidth(feeds[i], historyFeedWidth),
			items[i].CreatedAt.Format("2006-01-02 15:04:05"), items[i].TaskHash)
	}
}
