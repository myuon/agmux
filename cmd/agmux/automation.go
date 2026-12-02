package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/myuon/agmux/internal/automation"
	"github.com/myuon/agmux/internal/config"
	"github.com/spf13/cobra"
)

// automationAPI is a minimal HTTP client for the daemon's /api/automations
// endpoints. All automation CLI commands go through the HTTP API so that the
// running daemon (scheduler) always sees up-to-date data.
type automationAPI struct {
	baseURL string
	client  *http.Client
}

func newAutomationAPI() (*automationAPI, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	return &automationAPI{
		baseURL: fmt.Sprintf("http://localhost:%d", cfg.Server.Port),
		client:  http.DefaultClient,
	}, nil
}

// do sends an HTTP request to the daemon API. body (if non-nil) is encoded as
// JSON; out (if non-nil) receives the decoded JSON response. Non-2xx responses
// are returned as errors using the server's {"error": "..."} payload.
func (a *automationAPI) do(method, path string, body interface{}, out interface{}) error {
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.baseURL+path, reqBody)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return fmt.Errorf("request %s %s: %w (is the agmux server running?)", method, path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			Error string `json:"error"`
		}
		data, _ := io.ReadAll(resp.Body)
		if err := json.Unmarshal(data, &errResp); err == nil && errResp.Error != "" {
			return fmt.Errorf("%s", errResp.Error)
		}
		return fmt.Errorf("API returned status %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

func (a *automationAPI) list() ([]automation.Automation, error) {
	var automations []automation.Automation
	if err := a.do(http.MethodGet, "/api/automations", nil, &automations); err != nil {
		return nil, err
	}
	return automations, nil
}

// automationCreateRequest mirrors the server's automationRequest body.
type automationCreateRequest struct {
	Name           string   `json:"name"`
	Prompt         string   `json:"prompt"`
	TriggerType    string   `json:"triggerType"`
	TriggerValue   string   `json:"triggerValue"`
	ProjectPath    string   `json:"projectPath,omitempty"`
	Model          string   `json:"model,omitempty"`
	Enabled        bool     `json:"enabled"`
	MaxRuns        int      `json:"maxRuns,omitempty"`
	Until          string   `json:"until,omitempty"`
	WatchMetric    string   `json:"watchMetric,omitempty"`
	WatchDirection string   `json:"watchDirection,omitempty"`
	WatchTarget    *float64 `json:"watchTarget,omitempty"`
	// CreatedBySessionID is the calling agent session ($AGMUX_SESSION_ID).
	CreatedBySessionID string `json:"createdBySessionId,omitempty"`
}

func (a *automationAPI) create(req automationCreateRequest) (*automation.Automation, error) {
	var created automation.Automation
	if err := a.do(http.MethodPost, "/api/automations", req, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

func (a *automationAPI) get(id string) (*automation.Automation, error) {
	var got automation.Automation
	if err := a.do(http.MethodGet, "/api/automations/"+id, nil, &got); err != nil {
		return nil, err
	}
	return &got, nil
}

// update applies patch to the automation, keeping its ID. The current value
// is fetched first because PUT replaces the required fields.
func (a *automationAPI) update(id string, patch automation.Patch) (*automation.Automation, error) {
	cur, err := a.get(id)
	if err != nil {
		return nil, err
	}
	var updated automation.Automation
	if err := a.do(http.MethodPut, "/api/automations/"+id, patch.Body(*cur), &updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

func (a *automationAPI) setEnabled(id string, enabled bool) (*automation.Automation, error) {
	var updated automation.Automation
	body := map[string]bool{"enabled": enabled}
	if err := a.do(http.MethodPut, "/api/automations/"+id+"/enabled", body, &updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

func (a *automationAPI) delete(id string) error {
	return a.do(http.MethodDelete, "/api/automations/"+id, nil, nil)
}

func (a *automationAPI) listRuns(id string, limit int) ([]automation.Run, error) {
	path := "/api/automations/" + id + "/runs"
	if limit > 0 {
		path += fmt.Sprintf("?limit=%d", limit)
	}
	var runs []automation.Run
	if err := a.do(http.MethodGet, path, nil, &runs); err != nil {
		return nil, err
	}
	return runs, nil
}

// resolveAutomationID resolves a (possibly shortened) automation ID prefix to
// the full ID, mirroring the prefix matching used by `session history/info`.
func (a *automationAPI) resolveAutomationID(prefix string) (string, error) {
	automations, err := a.list()
	if err != nil {
		return "", err
	}
	matched := ""
	for _, au := range automations {
		if strings.HasPrefix(au.ID, prefix) {
			if matched != "" {
				return "", fmt.Errorf("ambiguous automation prefix %q: matches %s and %s", prefix, matched, au.ID)
			}
			matched = au.ID
		}
	}
	if matched == "" {
		return "", fmt.Errorf("no automation found matching prefix: %s", prefix)
	}
	return matched, nil
}

func automationCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "automation",
		Short: "Manage automations (scheduled prompts)",
	}

	cmd.AddCommand(automationListCmd())
	cmd.AddCommand(automationCreateCmd())
	cmd.AddCommand(automationUpdateCmd())
	cmd.AddCommand(automationEnableCmd())
	cmd.AddCommand(automationDisableCmd())
	cmd.AddCommand(automationDeleteCmd())
	cmd.AddCommand(automationRunsCmd())
	cmd.AddCommand(automationTaskCmd())

	return cmd
}

func formatTrigger(a automation.Automation) string {
	return fmt.Sprintf("%s(%s)", a.TriggerType, a.TriggerValue)
}

func automationListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all automations",
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := newAutomationAPI()
			if err != nil {
				return err
			}
			automations, err := api.list()
			if err != nil {
				return err
			}
			if len(automations) == 0 {
				fmt.Println("No automations found.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tNAME\tTRIGGER\tPROJECT\tMODEL\tENABLED")
			for _, a := range automations {
				id := a.ID
				if len(id) > 8 {
					id = id[:8]
				}
				project := a.ProjectPath
				if project == "" {
					project = "(controller)"
				}
				model := a.Model
				if model == "" {
					model = "(default)"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%v\n",
					id, a.Name, formatTrigger(a), project, model, a.Enabled)
			}
			w.Flush()
			return nil
		},
	}
}

func automationCreateCmd() *cobra.Command {
	var name string
	var prompt string
	var interval string
	var cron string
	var projectPath string
	var model string
	var disabled bool
	var queue bool
	var queueWait string
	var maxRuns int
	var until string
	var watchMetric string
	var watchDirection string
	var watchTarget float64

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new automation",
		Long: `Create a new automation that fires on a schedule and creates a session with the given prompt.

Specify exactly one of --interval (Go duration, e.g. "30m") or --cron (5-field cron expression, e.g. "0 9 * * 1-5").
Alternatively use --queue (experimental "loops" feature): fire while the automation has pending loop tasks and the previous run has finished; --queue-wait sets the wait time after the previous run. --max-runs / --until disable the automation automatically.
If --project is omitted, the automation runs in the controller area.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return fmt.Errorf("--name is required")
			}
			if prompt == "" {
				return fmt.Errorf("--prompt is required")
			}
			n := 0
			for _, set := range []bool{interval != "", cron != "", queue} {
				if set {
					n++
				}
			}
			if n != 1 {
				return fmt.Errorf("specify exactly one of --interval, --cron or --queue")
			}

			triggerType := string(automation.TriggerInterval)
			triggerValue := interval
			if queue {
				triggerType = string(automation.TriggerQueue)
				triggerValue = queueWait
			} else if cron != "" {
				triggerType = string(automation.TriggerCron)
				triggerValue = cron
			}

			if projectPath != "" {
				abs, err := filepath.Abs(projectPath)
				if err != nil {
					return fmt.Errorf("resolve project path: %w", err)
				}
				projectPath = abs
			}

			var target *float64
			if cmd.Flags().Changed("watch-target") {
				target = &watchTarget
			}
			api, err := newAutomationAPI()
			if err != nil {
				return err
			}
			created, err := api.create(automationCreateRequest{
				Name:           name,
				Prompt:         prompt,
				TriggerType:    triggerType,
				TriggerValue:   triggerValue,
				ProjectPath:    projectPath,
				Model:          model,
				Enabled:        !disabled,
				MaxRuns:        maxRuns,
				Until:          until,
				WatchMetric:    watchMetric,
				WatchDirection: watchDirection,
				WatchTarget:    target,

				CreatedBySessionID: os.Getenv("AGMUX_SESSION_ID"),
			})
			if err != nil {
				return err
			}
			fmt.Printf("Created automation: %s (id: %s)\n", created.Name, created.ID)
			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "Automation name (required)")
	cmd.Flags().StringVarP(&prompt, "prompt", "m", "", "Prompt sent to the agent when the automation fires (required)")
	cmd.Flags().StringVar(&interval, "interval", "", "Fire at a fixed interval (Go duration, e.g. 30m, 1h)")
	cmd.Flags().StringVar(&cron, "cron", "", "Fire on a cron schedule (5-field expression, e.g. \"0 9 * * 1-5\")")
	cmd.Flags().BoolVar(&queue, "queue", false, "Fire while pending loop tasks remain (requires experimental feature loops)")
	cmd.Flags().StringVar(&queueWait, "queue-wait", "", "With --queue: wait time after the previous run ends (Go duration, default 0s)")
	cmd.Flags().IntVar(&maxRuns, "max-runs", 0, "Disable automatically after this many successful runs (requires loops; 0 = unlimited)")
	cmd.Flags().StringVar(&until, "until", "", "Disable automatically after this time (RFC3339, requires loops)")
	cmd.Flags().StringVar(&watchMetric, "watch-metric", "", "Metric key (from loop_report) to watch for stagnation (requires loops)")
	cmd.Flags().StringVar(&watchDirection, "watch-direction", "", "Which direction of --watch-metric is better: higher or lower (required with --watch-metric)")
	cmd.Flags().Float64Var(&watchTarget, "watch-target", 0, "Goal value of --watch-metric; not judged as stagnating while the latest value has reached it (requires --watch-metric)")
	cmd.Flags().StringVarP(&projectPath, "project", "p", "", "Project directory path (default: controller area)")
	cmd.Flags().StringVar(&model, "model", "", "Model for the created session (default: provider default)")
	cmd.Flags().BoolVar(&disabled, "disabled", false, "Create the automation in disabled state")

	return cmd
}

// buildAutomationPatch turns the flags the user actually set into a Patch.
func buildAutomationPatch(cmd *cobra.Command, in io.Reader) (automation.Patch, error) {
	var p automation.Patch
	f := cmd.Flags()
	getS := func(n string) *string {
		if !f.Changed(n) {
			return nil
		}
		v, _ := f.GetString(n)
		return &v
	}
	p.Name = getS("name")
	p.Prompt = getS("prompt")
	p.Model = getS("model")
	p.Until = getS("until")
	p.WatchMetric = getS("watch-metric")
	p.WatchDirection = getS("watch-direction")
	p.ProjectPath = getS("project")
	if p.ProjectPath != nil && *p.ProjectPath != "" {
		abs, err := filepath.Abs(*p.ProjectPath)
		if err != nil {
			return p, fmt.Errorf("resolve project path: %w", err)
		}
		p.ProjectPath = &abs
	}
	if f.Changed("max-runs") {
		v, _ := f.GetInt("max-runs")
		p.MaxRuns = &v
	}
	if f.Changed("watch-target") {
		v, _ := f.GetFloat64("watch-target")
		p.WatchTarget = &v
	}
	if f.Changed("prompt-file") {
		if p.Prompt != nil {
			return p, fmt.Errorf("--prompt and --prompt-file cannot be used together")
		}
		path, _ := f.GetString("prompt-file")
		var data []byte
		var err error
		if path == "-" {
			data, err = io.ReadAll(in)
		} else {
			data, err = os.ReadFile(path)
		}
		if err != nil {
			return p, fmt.Errorf("read prompt file: %w", err)
		}
		s := string(data)
		p.Prompt = &s
	}
	n := 0
	set := func(t, v string) {
		n++
		p.TriggerType, p.TriggerValue = &t, &v
	}
	if f.Changed("interval") {
		v, _ := f.GetString("interval")
		set(string(automation.TriggerInterval), v)
	}
	if f.Changed("cron") {
		v, _ := f.GetString("cron")
		set(string(automation.TriggerCron), v)
	}
	if q, _ := f.GetBool("queue"); q {
		v, _ := f.GetString("queue-wait")
		set(string(automation.TriggerQueue), v)
	} else if f.Changed("queue-wait") {
		return p, fmt.Errorf("--queue-wait requires --queue")
	}
	if n > 1 {
		return p, fmt.Errorf("specify at most one of --interval, --cron or --queue")
	}
	return p, nil
}

func automationUpdateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an automation in place (the ID is kept)",
		Long: `Update an existing automation without recreating it, so its ID, run history and tasks are kept.
Only the flags you pass are changed; everything else keeps its stored value.
Use --prompt-file <path> to read a long prompt from a file ("-" reads standard input).
To change the trigger, pass exactly one of --interval, --cron or --queue.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			patch, err := buildAutomationPatch(cmd, cmd.InOrStdin())
			if err != nil {
				return err
			}
			api, err := newAutomationAPI()
			if err != nil {
				return err
			}
			id, err := api.resolveAutomationID(args[0])
			if err != nil {
				return err
			}
			updated, err := api.update(id, patch)
			if err != nil {
				return err
			}
			printAutomation(updated)
			return nil
		},
	}
	f := cmd.Flags()
	f.String("name", "", "New automation name")
	f.StringP("prompt", "m", "", "New prompt")
	f.String("prompt-file", "", "Read the new prompt from this file (\"-\" for stdin)")
	f.String("interval", "", "Change trigger to a fixed interval (Go duration)")
	f.String("cron", "", "Change trigger to a cron schedule (5-field expression)")
	f.Bool("queue", false, "Change trigger to queue (requires experimental feature loops)")
	f.String("queue-wait", "", "With --queue: wait time after the previous run ends")
	f.Int("max-runs", 0, "Disable automatically after this many successful runs (0 = unlimited)")
	f.String("until", "", "Disable automatically after this time (RFC3339; \"\" clears)")
	f.String("watch-metric", "", "Metric key to watch for stagnation (\"\" clears)")
	f.String("watch-direction", "", "higher or lower")
	f.Float64("watch-target", 0, "Goal value of --watch-metric")
	f.StringP("project", "p", "", "Project directory path (\"\" = controller area)")
	f.String("model", "", "Model for the created session (\"\" = provider default)")
	return cmd
}

func printAutomation(a *automation.Automation) {
	project := a.ProjectPath
	if project == "" {
		project = "(controller)"
	}
	model := a.Model
	if model == "" {
		model = "(default)"
	}
	fmt.Printf("Updated automation: %s (id: %s)\n", a.Name, a.ID)
	fmt.Printf("  trigger: %s\n  project: %s\n  model: %s\n  enabled: %v\n  prompt: %s\n",
		formatTrigger(*a), project, model, a.Enabled, a.Prompt)
}

func automationEnableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "enable <id>",
		Short: "Enable an automation",
		Args:  cobra.ExactArgs(1),
		RunE:  setAutomationEnabledRunE(true, "Automation enabled."),
	}
}

func automationDisableCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "disable <id>",
		Short: "Disable an automation",
		Args:  cobra.ExactArgs(1),
		RunE:  setAutomationEnabledRunE(false, "Automation disabled."),
	}
}

func setAutomationEnabledRunE(enabled bool, doneMsg string) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		api, err := newAutomationAPI()
		if err != nil {
			return err
		}
		id, err := api.resolveAutomationID(args[0])
		if err != nil {
			return err
		}
		if _, err := api.setEnabled(id, enabled); err != nil {
			return err
		}
		fmt.Println(doneMsg)
		return nil
	}
}

func automationDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an automation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := newAutomationAPI()
			if err != nil {
				return err
			}
			id, err := api.resolveAutomationID(args[0])
			if err != nil {
				return err
			}
			if err := api.delete(id); err != nil {
				return err
			}
			fmt.Println("Automation deleted.")
			return nil
		},
	}
}

func automationRunsCmd() *cobra.Command {
	var limit int

	cmd := &cobra.Command{
		Use:   "runs <id>",
		Short: "Show execution history of an automation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := newAutomationAPI()
			if err != nil {
				return err
			}
			id, err := api.resolveAutomationID(args[0])
			if err != nil {
				return err
			}
			runs, err := api.listRuns(id, limit)
			if err != nil {
				return err
			}
			if len(runs) == 0 {
				fmt.Println("No runs found.")
				return nil
			}

			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "FIRED_AT\tSTATUS\tSESSION\tMESSAGE")
			for _, r := range runs {
				sessionID := r.SessionID
				if len(sessionID) > 8 {
					sessionID = sessionID[:8]
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
					r.FiredAt.Local().Format("2006-01-02 15:04:05"), r.Status, sessionID, r.Message)
			}
			w.Flush()
			return nil
		},
	}

	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "Max number of runs to show")

	return cmd
}
