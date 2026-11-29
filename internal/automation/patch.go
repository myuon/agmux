package automation

// Patch is a partial update of an automation. Nil fields are left as stored.
type Patch struct {
	Name           *string
	Prompt         *string
	TriggerType    *string
	TriggerValue   *string
	ProjectPath    *string
	Model          *string
	Enabled        *bool
	MaxRuns        *int
	Until          *string
	WatchMetric    *string
	WatchDirection *string
	WatchTarget    *float64
}

// Body builds the PUT /api/automations/{id} request body. The endpoint
// replaces name/prompt/trigger/projectPath/enabled, so those are filled from
// the current automation; the optional fields (model, maxRuns, until, watch*)
// are only included when the patch sets them, so the server keeps the stored
// value otherwise.
func (p Patch) Body(cur Automation) map[string]interface{} {
	str := func(v *string, d string) string {
		if v != nil {
			return *v
		}
		return d
	}
	enabled := cur.Enabled
	if p.Enabled != nil {
		enabled = *p.Enabled
	}
	body := map[string]interface{}{
		"name":         str(p.Name, cur.Name),
		"prompt":       str(p.Prompt, cur.Prompt),
		"triggerType":  str(p.TriggerType, string(cur.TriggerType)),
		"triggerValue": str(p.TriggerValue, cur.TriggerValue),
		"projectPath":  str(p.ProjectPath, cur.ProjectPath),
		"enabled":      enabled,
	}
	if p.Model != nil {
		body["model"] = *p.Model
	}
	if p.MaxRuns != nil {
		body["maxRuns"] = *p.MaxRuns
	}
	if p.Until != nil {
		body["until"] = *p.Until
	}
	if p.WatchMetric != nil {
		body["watchMetric"] = *p.WatchMetric
	}
	if p.WatchDirection != nil {
		body["watchDirection"] = *p.WatchDirection
	}
	if p.WatchTarget != nil {
		body["watchTarget"] = *p.WatchTarget
	}
	return body
}
