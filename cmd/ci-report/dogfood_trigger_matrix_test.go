package main

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

type workflowJob struct {
	name  string
	needs []string
	ifExp string
}

type dogfoodWorkflowModel struct {
	events      []string
	jobs        map[string]workflowJob
	order       []string
	lanes       []string
	laneDefault string
}

func parseDogfoodWorkflow(t *testing.T, content string) dogfoodWorkflowModel {
	t.Helper()
	lines := strings.Split(content, "\n")
	model := dogfoodWorkflowModel{jobs: map[string]workflowJob{}}
	for i, line := range lines {
		if line == "'on':" || line == "on:" {
			for j := i + 1; j < len(lines); j++ {
				current := lines[j]
				if current != "" && !strings.HasPrefix(current, " ") && !strings.HasPrefix(current, "#") {
					break
				}
				if strings.HasPrefix(current, "  ") && !strings.HasPrefix(current, "   ") && strings.HasSuffix(strings.TrimSpace(current), ":") {
					model.events = append(model.events, strings.TrimSuffix(strings.TrimSpace(current), ":"))
				}
			}
			break
		}
	}
	for i, line := range lines {
		if line != "jobs:" {
			continue
		}
		currentName := ""
		var block []string
		flush := func() {
			if currentName == "" {
				return
			}
			job := workflowJob{name: currentName}
			for k := 0; k < len(block); k++ {
				entry := block[k]
				trimmed := strings.TrimSpace(entry)
				if len(entry)-len(strings.TrimLeft(entry, " ")) != 4 {
					continue
				}
				if strings.HasPrefix(trimmed, "needs:") {
					value := strings.TrimSpace(strings.TrimPrefix(trimmed, "needs:"))
					value = strings.TrimPrefix(value, "[")
					value = strings.TrimSuffix(value, "]")
					for _, need := range strings.Split(value, ",") {
						if need = strings.TrimSpace(need); need != "" {
							job.needs = append(job.needs, need)
						}
					}
				}
				if strings.HasPrefix(trimmed, "if:") {
					value := strings.TrimSpace(strings.TrimPrefix(trimmed, "if:"))
					if value == ">-" || value == ">" || value == "|" {
						var parts []string
						for m := k + 1; m < len(block); m++ {
							next := block[m]
							if strings.TrimSpace(next) == "" {
								continue
							}
							if len(next)-len(strings.TrimLeft(next, " ")) <= 4 {
								break
							}
							parts = append(parts, strings.TrimSpace(next))
							k = m
						}
						value = strings.Join(parts, " ")
					}
					job.ifExp = value
				}
			}
			model.jobs[currentName] = job
			model.order = append(model.order, currentName)
		}
		for j := i + 1; j < len(lines); j++ {
			current := lines[j]
			if current != "" && !strings.HasPrefix(current, " ") {
				break
			}
			if strings.HasPrefix(current, "  ") && !strings.HasPrefix(current, "   ") && strings.HasSuffix(strings.TrimSpace(current), ":") {
				flush()
				currentName = strings.TrimSuffix(strings.TrimSpace(current), ":")
				block = nil
				continue
			}
			if currentName != "" {
				block = append(block, current)
			}
		}
		flush()
		break
	}
	// Parse workflow_dispatch lane options and default.
	dispatchIndex := strings.Index(content, "  workflow_dispatch:\n")
	if dispatchIndex >= 0 {
		dispatch := content[dispatchIndex:]
		laneIndex := strings.Index(dispatch, "      lane:\n")
		if laneIndex >= 0 {
			laneBlock := dispatch[laneIndex:]
			if next := strings.Index(laneBlock, "\n      run_id:"); next >= 0 {
				laneBlock = laneBlock[:next]
			}
			inOptions := false
			for _, line := range strings.Split(laneBlock, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "default:") {
					model.laneDefault = strings.TrimSpace(strings.TrimPrefix(trimmed, "default:"))
				}
				if trimmed == "options:" {
					inOptions = true
					continue
				}
				if inOptions && strings.HasPrefix(trimmed, "- ") {
					model.lanes = append(model.lanes, strings.TrimSpace(strings.TrimPrefix(trimmed, "- ")))
				} else if inOptions && trimmed != "" {
					inOptions = false
				}
			}
		}
	}
	return model
}

type triggerExpr struct {
	tokens []string
	pos    int
}

func tokenizeTriggerExpr(input string) ([]string, error) {
	input = strings.TrimSpace(input)
	if strings.HasPrefix(input, "${{") && strings.HasSuffix(input, "}}") {
		input = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(input, "${{"), "}}"))
	}
	var tokens []string
	for i := 0; i < len(input); {
		c := input[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n':
			i++
		case c == '\'':
			j := i + 1
			for j < len(input) && input[j] != '\'' {
				j++
			}
			if j >= len(input) {
				return nil, fmt.Errorf("unterminated string in %q", input)
			}
			tokens = append(tokens, input[i:j+1])
			i = j + 1
		case strings.HasPrefix(input[i:], "||"), strings.HasPrefix(input[i:], "&&"),
			strings.HasPrefix(input[i:], "=="), strings.HasPrefix(input[i:], "!="):
			tokens = append(tokens, input[i:i+2])
			i += 2
		case c == '!' || c == '(' || c == ')' || c == ',':
			tokens = append(tokens, string(c))
			i++
		default:
			j := i
			for j < len(input) && !strings.ContainsRune(" \t\n!()=,&|", rune(input[j])) {
				j++
			}
			if j == i {
				return nil, fmt.Errorf("unexpected character %q in %q", c, input)
			}
			tokens = append(tokens, input[i:j])
			i = j
		}
	}
	return tokens, nil
}

func evalTriggerExpr(input string, context map[string]any) (bool, error) {
	tokens, err := tokenizeTriggerExpr(input)
	if err != nil {
		return false, err
	}
	parser := &triggerExpr{tokens: tokens}
	value, err := parser.parseOr(context)
	if err != nil {
		return false, err
	}
	if parser.pos != len(tokens) {
		return false, fmt.Errorf("unexpected trailing token %q in %q", tokens[parser.pos], input)
	}
	return truthy(value), nil
}

func (p *triggerExpr) peek() string {
	if p.pos >= len(p.tokens) {
		return ""
	}
	return p.tokens[p.pos]
}

func (p *triggerExpr) parseOr(ctx map[string]any) (any, error) {
	left, err := p.parseAnd(ctx)
	if err != nil {
		return nil, err
	}
	for p.peek() == "||" {
		p.pos++
		right, err := p.parseAnd(ctx)
		if err != nil {
			return nil, err
		}
		left = truthy(left) || truthy(right)
	}
	return left, nil
}

func (p *triggerExpr) parseAnd(ctx map[string]any) (any, error) {
	left, err := p.parseEq(ctx)
	if err != nil {
		return nil, err
	}
	for p.peek() == "&&" {
		p.pos++
		right, err := p.parseEq(ctx)
		if err != nil {
			return nil, err
		}
		left = truthy(left) && truthy(right)
	}
	return left, nil
}

func (p *triggerExpr) parseEq(ctx map[string]any) (any, error) {
	left, err := p.parseUnary(ctx)
	if err != nil {
		return nil, err
	}
	for p.peek() == "==" || p.peek() == "!=" {
		op := p.peek()
		p.pos++
		right, err := p.parseUnary(ctx)
		if err != nil {
			return nil, err
		}
		equal := fmt.Sprint(left) == fmt.Sprint(right)
		if op == "!=" {
			equal = !equal
		}
		left = equal
	}
	return left, nil
}

func (p *triggerExpr) parseUnary(ctx map[string]any) (any, error) {
	if p.peek() == "!" {
		p.pos++
		value, err := p.parseUnary(ctx)
		if err != nil {
			return nil, err
		}
		return !truthy(value), nil
	}
	return p.parsePrimary(ctx)
}

func (p *triggerExpr) parsePrimary(ctx map[string]any) (any, error) {
	token := p.peek()
	if token == "" {
		return nil, fmt.Errorf("unexpected end of expression")
	}
	p.pos++
	if token == "(" {
		value, err := p.parseOr(ctx)
		if err != nil {
			return nil, err
		}
		if p.peek() != ")" {
			return nil, fmt.Errorf("missing closing parenthesis")
		}
		p.pos++
		return value, nil
	}
	if strings.HasPrefix(token, "'") {
		return strings.Trim(token, "'"), nil
	}
	if token == "true" {
		return true, nil
	}
	if token == "false" {
		return false, nil
	}
	if p.peek() == "(" {
		// Status function such as always()/success()/failure()/cancelled().
		p.pos++
		var args []any
		for p.peek() != ")" {
			arg, err := p.parseOr(ctx)
			if err != nil {
				return nil, err
			}
			args = append(args, arg)
			if p.peek() == "," {
				p.pos++
			}
		}
		p.pos++
		switch token {
		case "always", "success":
			return true, nil
		case "failure", "cancelled":
			return false, nil
		default:
			return nil, fmt.Errorf("unsupported function %q", token)
		}
	}
	value, ok := ctx[token]
	if !ok {
		return nil, fmt.Errorf("unknown context %q", token)
	}
	return value, nil
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		return typed != ""
	case nil:
		return false
	default:
		return true
	}
}

type triggerScenario struct {
	name               string
	eventName          string
	lane               string
	ref                string
	wfEvent            string
	wfBranch           string
	wfConclusion       string
	sourceTrusted      string
	sourceConclusion   string
	sourceReportState  string
	sourceReportResult string
	releaseAvailable   string
	prepareResult      string
	publishSkip        string
	expected           []string
}

func simulateDogfoodJobs(t *testing.T, model dogfoodWorkflowModel, scenario triggerScenario) []string {
	t.Helper()
	ref := scenario.ref
	if ref == "" {
		ref = "refs/heads/main"
	}
	sourceTrusted := scenario.sourceTrusted
	if sourceTrusted == "" {
		sourceTrusted = "false"
	}
	sourceConclusion := scenario.sourceConclusion
	if sourceConclusion == "" {
		sourceConclusion = "success"
	}
	reportState := scenario.sourceReportState
	if reportState == "" {
		reportState = "built"
	}
	reportResult := scenario.sourceReportResult
	if reportResult == "" {
		reportResult = "success"
	}
	releaseAvailable := scenario.releaseAvailable
	if releaseAvailable == "" {
		releaseAvailable = "true"
	}
	prepareResult := scenario.prepareResult
	if prepareResult == "" {
		prepareResult = "success"
	}
	publishSkip := scenario.publishSkip
	if publishSkip == "" {
		publishSkip = "false"
	}
	results := map[string]string{}
	outputs := map[string]map[string]string{}
	ctx := map[string]any{
		"github.event_name":                     scenario.eventName,
		"github.ref":                            ref,
		"github.event.workflow_run.event":       scenario.wfEvent,
		"github.event.workflow_run.head_branch": scenario.wfBranch,
		"github.event.workflow_run.conclusion":  scenario.wfConclusion,
		"inputs.lane":                           scenario.lane,
	}
	serviceNeeds := func() {
		for name, result := range results {
			ctx["needs."+name+".result"] = result
			for key, value := range outputs[name] {
				ctx["needs."+name+".outputs."+key] = value
			}
		}
	}
	var running []string
	for _, name := range model.order {
		job := model.jobs[name]
		serviceNeeds()
		depsOK := true
		for _, need := range job.needs {
			result, ok := results[need]
			if !ok || result != "success" {
				depsOK = false
			}
		}
		condition := job.ifExp
		if condition == "" {
			condition = "success()"
		}
		hasAlways := strings.Contains(condition, "always()")
		if !depsOK && !hasAlways {
			results[name] = "skipped"
			continue
		}
		ok, err := evalTriggerExpr(condition, ctx)
		if err != nil {
			t.Fatalf("scenario %s job %s: %v", scenario.name, name, err)
		}
		if !ok {
			results[name] = "skipped"
			continue
		}
		result := "success"
		switch name {
		case "source-report":
			result = reportResult
			outputs[name] = map[string]string{"report_state": reportState}
		case "resolve":
			outputs[name] = map[string]string{"trusted": sourceTrusted, "conclusion": sourceConclusion}
		case "publish-pages":
			outputs[name] = map[string]string{"skip_publication": publishSkip}
		case "prepare":
			result = prepareResult
			outputs[name] = map[string]string{"available": releaseAvailable}
		}
		results[name] = result
		if result == "success" {
			running = append(running, name)
		}
	}
	sort.Strings(running)
	return running
}

func TestDogfoodTriggerMatrixBehavior(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	model := parseDogfoodWorkflow(t, readContractFile(t, root, ".github/workflows/dogfood.yml"))
	if strings.Join(model.events, ",") != "workflow_run,schedule,workflow_dispatch" {
		t.Fatalf("unexpected dogfood workflow events: %v", model.events)
	}
	if strings.Join(model.lanes, ",") != "source,released,minimal,rich" {
		t.Fatalf("unexpected manual dispatch lanes: %v", model.lanes)
	}
	if model.laneDefault != "source" {
		t.Fatalf("manual dispatch default lane = %q, want source", model.laneDefault)
	}
	if len(model.jobs) != 10 {
		t.Fatalf("expected 10 dogfood jobs, got %d: %v", len(model.jobs), model.order)
	}

	scenarios := []triggerScenario{
		{
			name: "workflow_run PR completed", eventName: "workflow_run", wfEvent: "pull_request", wfBranch: "feat/x", wfConclusion: "success",
			sourceTrusted: "false", expected: []string{"report-minimal", "resolve", "source-report"},
		},
		{
			name: "workflow_run push main success release available", eventName: "workflow_run", wfEvent: "push", wfBranch: "main", wfConclusion: "success",
			sourceTrusted: "true", releaseAvailable: "true", expected: allLanesExcept("report-rich"),
		},
		{
			name: "workflow_run push main success release unavailable", eventName: "workflow_run", wfEvent: "push", wfBranch: "main", wfConclusion: "success",
			sourceTrusted: "true", releaseAvailable: "false", expected: []string{"deploy-pages", "prepare", "publish-pages", "released-summary", "report-minimal", "resolve", "source-report"},
		},
		{
			name: "workflow_run push main success stale publication skipped", eventName: "workflow_run", wfEvent: "push", wfBranch: "main", wfConclusion: "success",
			sourceTrusted: "true", releaseAvailable: "false", publishSkip: "true",
			expected: []string{"prepare", "publish-pages", "released-summary", "report-minimal", "resolve", "source-report"},
		},
		{
			name: "workflow_run push main failed", eventName: "workflow_run", wfEvent: "push", wfBranch: "main", wfConclusion: "failure",
			sourceTrusted: "true", sourceConclusion: "failure", sourceReportState: "unavailable",
			expected: []string{"report-minimal", "resolve", "source-report"},
		},
		{
			name: "scheduled main report", eventName: "schedule", sourceTrusted: "true",
			expected: []string{"deploy-pages", "publish-pages", "resolve", "source-report"},
		},
		{
			name: "manual source lane", eventName: "workflow_dispatch", lane: "source", wfEvent: "push", wfBranch: "main", wfConclusion: "success",
			sourceTrusted: "true", expected: []string{"deploy-pages", "publish-pages", "resolve", "source-report"},
		},
		{
			name: "manual source lane from non-main ref", eventName: "workflow_dispatch", lane: "source", ref: "refs/heads/feature/x",
			sourceTrusted: "true", expected: []string{"resolve", "source-report"},
		},
		{
			name: "manual released lane", eventName: "workflow_dispatch", lane: "released", wfEvent: "push", wfBranch: "main", wfConclusion: "success",
			sourceTrusted: "true", releaseAvailable: "true", expected: []string{"prepare", "released-publish", "released-report", "released-summary", "resolve"},
		},
		{
			name: "manual released lane release unavailable", eventName: "workflow_dispatch", lane: "released", wfEvent: "push", wfBranch: "main", wfConclusion: "success",
			sourceTrusted: "true", releaseAvailable: "false", expected: []string{"prepare", "released-summary", "resolve"},
		},
		{
			name: "manual released lane non-main ref executes nothing", eventName: "workflow_dispatch", lane: "released", ref: "refs/heads/feature/x",
			sourceTrusted: "true", expected: nil,
		},
		{
			name: "manual released lane preparation failure reports blocked summary", eventName: "workflow_dispatch", lane: "released",
			wfEvent: "push", wfBranch: "main", wfConclusion: "success", sourceTrusted: "true", prepareResult: "failure",
			expected: []string{"released-summary", "resolve"},
		},
		{
			name: "manual minimal lane", eventName: "workflow_dispatch", lane: "minimal", expected: []string{"report-minimal"},
		},
		{
			name: "manual rich lane", eventName: "workflow_dispatch", lane: "rich", expected: []string{"report-rich"},
		},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			got := simulateDogfoodJobs(t, model, scenario)
			want := append([]string(nil), scenario.expected...)
			sort.Strings(want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("running jobs = %v, want %v", got, want)
			}
		})
	}
}

func allLanesExcept(excluded ...string) []string {
	all := []string{"resolve", "source-report", "publish-pages", "deploy-pages", "prepare", "released-report", "released-publish", "released-summary", "report-minimal", "report-rich"}
	var out []string
	for _, name := range all {
		skip := false
		for _, exclude := range excluded {
			if name == exclude {
				skip = true
			}
		}
		if !skip {
			out = append(out, name)
		}
	}
	return out
}
