package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"agentgo/internal/governance"
)

// A task graph is the manager handing the team a whole job at once: tasks, and which of them need the results of
// which. The scheduler (driveGraph) starts a task when everything it depends on is done, never more than the
// concurrency limit at a time, passes the finished results on to their dependents, and reports when nothing can
// move any more. The state lives in team_runs/team_tasks; a task's life is told by its board record.

// TaskSpec is one task of the graph as the manager writes it.
type TaskSpec struct {
	ID        string   `json:"id" jsonschema:"description=Short id of the task inside this graph (letters, digits, - and _), for example t1"`
	Title     string   `json:"title,omitempty" jsonschema:"description=Short heading (under 20 characters) shown on the team board"`
	Agent     string   `json:"agent" jsonschema:"description=Name or id of the team member who does it"`
	Task      string   `json:"task" jsonschema:"description=What the member must do; say what to deliver"`
	DependsOn []string `json:"depends_on,omitempty" jsonschema:"description=Ids of the tasks that must be done first; their results are handed to this one"`
	// Deliverables are checked after the member reports done: a missing or empty file fails the task.
	Deliverables []string `json:"deliverables,omitempty" jsonschema:"description=Workspace-relative paths of the files this task must leave behind (for example outputs/report.md). After the member reports done the system checks they exist and are not empty; if not the task fails and what depends on it is skipped. Name them whenever the task produces files"`
}

type graphLimits struct {
	maxTasks      int
	maxConcurrent int // per graph
	globalSlots   int // across all graphs
	resultRunes   int // how much of an upstream result a dependent is given
	maxTokens     int64
}

// loadGraphLimits reads the limits from the environment. None of the numbers is measured; they are settings.
func loadGraphLimits() graphLimits {
	return graphLimits{
		maxTasks:      envPositive("AGENTGO_TASKGRAPH_MAX_TASKS", 12),
		maxConcurrent: envPositive("AGENTGO_TASKGRAPH_MAX_CONCURRENT", 3),
		globalSlots:   envPositive("AGENTGO_TASKGRAPH_GLOBAL_CONCURRENT", 6),
		resultRunes:   envPositive("AGENTGO_TASKGRAPH_RESULT_RUNES", 3000),
		maxTokens:     int64(envNonNegative("AGENTGO_TASKGRAPH_MAX_TOKENS", 1_000_000)),
	}
}

func envPositive(name string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && n > 0 {
		return n
	}
	return def
}

func envNonNegative(name string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name))); err == nil && n >= 0 {
		return n
	}
	return def
}

// TaskGraphEnabled is false when AGENTGO_TASKGRAPH=0.
func TaskGraphEnabled() bool { return strings.TrimSpace(os.Getenv("AGENTGO_TASKGRAPH")) != "0" }

var taskIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// validateTaskGraph checks the shape of a graph: how many tasks, ids, who each task waits for, and that nothing
// waits for itself, directly or around a loop. It does not look at members.
func validateTaskGraph(specs []TaskSpec, maxTasks int) error {
	if len(specs) == 0 {
		return errors.New("tasks 不能为空")
	}
	if len(specs) > maxTasks {
		return fmt.Errorf("一张任务图最多 %d 个任务，现在有 %d 个；请拆成几张或合并任务", maxTasks, len(specs))
	}
	index := map[string]int{}
	for i, t := range specs {
		if !taskIDPattern.MatchString(t.ID) {
			return fmt.Errorf("任务编号「%s」不合法：只能用字母、数字、- 和 _，最长 40 个字符", t.ID)
		}
		if _, dup := index[t.ID]; dup {
			return fmt.Errorf("任务编号「%s」重复了", t.ID)
		}
		index[t.ID] = i
		if strings.TrimSpace(t.Agent) == "" {
			return fmt.Errorf("任务「%s」没有指定成员（agent）", t.ID)
		}
		if strings.TrimSpace(t.Task) == "" {
			return fmt.Errorf("任务「%s」没有写任务内容（task）", t.ID)
		}
		if _, err := cleanDeliverables(t.ID, t.Deliverables); err != nil {
			return err
		}
	}
	waiting := make([]int, len(specs)) // unmet dependencies, for the topological pass
	dependents := make([][]int, len(specs))
	for i, t := range specs {
		seen := map[string]bool{}
		for _, d := range t.DependsOn {
			j, ok := index[d]
			switch {
			case d == t.ID:
				return fmt.Errorf("任务「%s」依赖了它自己", t.ID)
			case !ok:
				return fmt.Errorf("任务「%s」依赖的「%s」不在这张图里", t.ID, d)
			case seen[d]:
				continue
			}
			seen[d] = true
			waiting[i]++
			dependents[j] = append(dependents[j], i)
		}
	}
	var queue []int
	for i, n := range waiting {
		if n == 0 {
			queue = append(queue, i)
		}
	}
	reached := 0
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		reached++
		for _, d := range dependents[i] {
			if waiting[d]--; waiting[d] == 0 {
				queue = append(queue, d)
			}
		}
	}
	if reached != len(specs) {
		var loop []string
		for i, n := range waiting {
			if n > 0 {
				loop = append(loop, specs[i].ID)
			}
		}
		return fmt.Errorf("任务之间的依赖绕成了圈，涉及：%s", strings.Join(loop, "、"))
	}
	return nil
}

// graphHash identifies a graph by what it asks for, so the same graph submitted twice in a conversation is one.
func graphHash(sessionID string, specs []TaskSpec) string {
	norm := make([]TaskSpec, len(specs))
	for i, t := range specs {
		deps := append([]string(nil), t.DependsOn...)
		sort.Strings(deps)
		files, _ := cleanDeliverables(t.ID, t.Deliverables)
		norm[i] = TaskSpec{ID: t.ID, Agent: strings.TrimSpace(t.Agent), Task: strings.TrimSpace(t.Task), DependsOn: deps, Deliverables: files}
	}
	sort.Slice(norm, func(i, j int) bool { return norm[i].ID < norm[j].ID })
	raw, _ := json.Marshal(struct {
		S string
		T []TaskSpec
	}{sessionID, norm})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:24]
}

// tokenBudget counts the tokens the members of one graph spend. It sits in front of whatever observer the run had.
type tokenBudget struct {
	limit int64 // 0: unlimited
	used  atomic.Int64
	next  UsageObserver
}

func (b *tokenBudget) ModelUsage(prompt, completion int) {
	b.used.Add(int64(prompt + completion))
	if b.next != nil {
		b.next.ModelUsage(prompt, completion)
	}
}

func (b *tokenBudget) exhausted() bool { return b.limit > 0 && b.used.Load() >= b.limit }

// graphRun is what the scheduler keeps in memory about a graph it is running: the context the manager's call had
// (without its cancellation, so a later continuation still has the same session, governance and observers).
type graphRun struct {
	id       string
	session  string
	base     context.Context
	cfg      LLMSettings
	depth    int // the manager's delegation depth; the tasks run one below
	profiles map[string]SubagentDef
	maxConc  int
	budget   *tokenBudget
	limits   graphLimits

	deliverables map[string][]string // task local id -> files it must leave (see auditDeliverables)
	audited      map[string]bool     // tasks whose deliverables were already checked

	mu      sync.Mutex
	driving bool
	wake    chan struct{}
}

var graphRuns = struct {
	sync.Mutex
	m map[string]*graphRun
}{m: map[string]*graphRun{}}

func lookupGraph(id string) *graphRun {
	graphRuns.Lock()
	defer graphRuns.Unlock()
	return graphRuns.m[id]
}

func forgetGraph(id string) {
	graphRuns.Lock()
	delete(graphRuns.m, id)
	graphRuns.Unlock()
}

// graphSlots caps the member runs of all graphs together.
var graphSlots = struct {
	once sync.Once
	ch   chan struct{}
}{}

func graphSlot(ctx context.Context, n int) (release func(), err error) {
	graphSlots.once.Do(func() { graphSlots.ch = make(chan struct{}, n) })
	select {
	case graphSlots.ch <- struct{}{}:
		return func() { <-graphSlots.ch }, nil
	case <-ctx.Done():
		return func() {}, ctx.Err()
	}
}

// GraphReport is a graph as the manager and the screen read it.
type GraphReport struct {
	Run   TeamRun    `json:"run"`
	Tasks []TeamTask `json:"tasks"`
}

// SetGraphDoneHook sets what is told when a graph that went on after the manager's call returned (a member was
// approved and the rest ran) has finished. The host writes it into the manager's conversation.
func (r *Runner) SetGraphDoneHook(h func(ctx context.Context, rep GraphReport)) { r.graphDone = h }

// StartTaskGraph validates, stores and runs a graph for the manager's conversation, and returns its report when
// nothing can move without the person (done, failed, or a member waits for them). A graph with the same content
// that is still unfinished is not started again: its report is returned.
func (r *Runner) StartTaskGraph(ctx context.Context, cfg LLMSettings, sessionID, goal string, specs []TaskSpec, wantConc int) (GraphReport, bool, error) {
	store := r.teamStore
	if store == nil || r.subagentReg == nil {
		return GraphReport{}, false, errors.New("团队没有可用的成员名册")
	}
	lim := loadGraphLimits()
	if err := validateTaskGraph(specs, lim.maxTasks); err != nil {
		return GraphReport{}, false, err
	}
	profiles := map[string]SubagentDef{}
	deliverables := map[string][]string{}
	tasks := make([]TeamTask, len(specs))
	for i, t := range specs {
		def, ok, err := r.subagentReg.Get(ctx, t.Agent)
		if err != nil {
			return GraphReport{}, false, err
		}
		if !ok || !def.Enabled {
			return GraphReport{}, false, fmt.Errorf("任务「%s」指定的成员「%s」不在名册里或已停用；先用名册里的成员名", t.ID, t.Agent)
		}
		profiles[t.ID] = def
		deliverables[t.ID], _ = cleanDeliverables(t.ID, t.Deliverables)
		title := t.Title
		if strings.TrimSpace(title) == "" {
			title = t.Task
		}
		deps := t.DependsOn
		if deps == nil {
			deps = []string{}
		}
		tasks[i] = TeamTask{LocalID: t.ID, AgentID: def.ID, AgentName: MemberLabel(def), Title: title, Task: strings.TrimSpace(t.Task), DependsOn: deps}
	}
	hash := graphHash(sessionID, specs)
	if run, ok, err := store.ActiveRunByHash(ctx, sessionID, hash); err != nil {
		return GraphReport{}, false, err
	} else if ok {
		rep, err := r.graphReport(ctx, run.ID)
		return rep, true, err
	}
	conc := lim.maxConcurrent
	if wantConc > 0 && wantConc < conc {
		conc = wantConc
	}
	run, err := store.CreateRun(ctx, sessionID, goal, hash, conc, tasks)
	if err != nil {
		return GraphReport{}, false, err
	}
	budget := &tokenBudget{limit: lim.maxTokens, next: usageObserverFrom(ctx)}
	dctx := WithUsageObserver(ctx, budget)
	gr := &graphRun{
		id: run.ID, session: sessionID, base: context.WithoutCancel(dctx), cfg: cfg, depth: governance.SubagentDepth(ctx),
		profiles: profiles, deliverables: deliverables, audited: map[string]bool{}, maxConc: conc, budget: budget, limits: lim, wake: make(chan struct{}, 1), driving: true,
	}
	graphRuns.Lock()
	graphRuns.m[run.ID] = gr
	graphRuns.Unlock()
	r.driveGraph(dctx, gr, false)
	rep, err := r.graphReport(ctx, run.ID)
	return rep, false, err
}

// ContinueGraph tells a graph its tasks changed (a member the person approved has finished): whatever is ready
// now is started. It reports whether the scheduler still knows the graph; one that does not (it was closed, or
// the process restarted) is left as it is.
func (r *Runner) ContinueGraph(runID string) bool {
	gr := lookupGraph(runID)
	if gr == nil {
		return false
	}
	gr.mu.Lock()
	if gr.driving {
		select {
		case gr.wake <- struct{}{}:
		default:
		}
		gr.mu.Unlock()
		return true
	}
	gr.driving = true
	gr.mu.Unlock()
	go r.driveGraph(gr.base, gr, true)
	return true
}

// RunOfHandoff names the graph a board record belongs to.
func (r *Runner) RunOfHandoff(ctx context.Context, handoffID string) string {
	if r == nil || r.teamStore == nil {
		return ""
	}
	id, _ := r.teamStore.RunOfHandoff(ctx, handoffID)
	return id
}

func (r *Runner) graphReport(ctx context.Context, runID string) (GraphReport, error) {
	run, ok, err := r.teamStore.GetRun(ctx, runID)
	if err != nil {
		return GraphReport{}, err
	}
	if !ok {
		return GraphReport{}, fmt.Errorf("没有这张任务图：%s", runID)
	}
	tasks, err := r.teamStore.Tasks(ctx, runID)
	return GraphReport{Run: run, Tasks: tasks}, err
}

func countStatus(tasks []TeamTask, status string) int {
	n := 0
	for _, t := range tasks {
		if t.Status == status {
			n++
		}
	}
	return n
}

// blockedBy says why a pending task can never start ("" when nothing stops it): a task it depends on ended
// without a result.
func blockedBy(t TeamTask, byLocal map[string]TeamTask) string {
	for _, d := range t.DependsOn {
		switch up := byLocal[d]; up.Status {
		case HandoffFailed, HandoffCanceled, TaskSkipped:
			return fmt.Sprintf("依赖的「%s」没有完成（%s）", d, up.Status)
		}
	}
	return ""
}

func ready(t TeamTask, byLocal map[string]TeamTask) bool {
	if t.Status != TaskPending {
		return false
	}
	for _, d := range t.DependsOn {
		if byLocal[d].Status != HandoffDone {
			return false
		}
	}
	return true
}

// driveGraph is the scheduler loop of one graph. It reads the tasks from the store on every pass, so a task that
// finished, was stopped or was answered by the person is seen the same way. It returns when nothing is running and
// nothing is ready.
func (r *Runner) driveGraph(ctx context.Context, gr *graphRun, background bool) {
	store := r.teamStore
	events := make(chan struct{}, gr.limits.maxTasks+4)
	inflight, stopped := 0, false
	for {
		tasks, err := store.Tasks(context.WithoutCancel(ctx), gr.id)
		if err != nil {
			r.endDriving(gr, "读任务图失败："+err.Error(), HandoffFailed)
			return
		}
		byLocal := map[string]TeamTask{}
		for _, t := range tasks {
			byLocal[t.LocalID] = t
		}
		r.auditDeliverables(ctx, gr, tasks, byLocal)
		settle := func(t TeamTask, status, reason string) {
			if ok, _ := store.EndPendingTask(context.WithoutCancel(ctx), t.ID, status, reason); ok {
				t.Status, t.Result = status, reason
				byLocal[t.LocalID] = t
			}
		}
		if !stopped && ctx.Err() != nil {
			stopped = true
		}
		for changed := true; changed; {
			changed = false
			for _, t := range tasks {
				t = byLocal[t.LocalID]
				if t.Status != TaskPending {
					continue
				}
				switch reason := blockedBy(t, byLocal); {
				case stopped:
					settle(t, HandoffCanceled, "经理这一轮被停止，这项任务没有开始")
					changed = true
				case reason != "":
					settle(t, TaskSkipped, reason)
					changed = true
				case gr.budget.exhausted():
					settle(t, TaskSkipped, "这张任务图的 token 预算用完了，这项任务没有开始")
					changed = true
				}
			}
		}
		for _, t := range tasks {
			t = byLocal[t.LocalID]
			if inflight >= gr.maxConc || stopped || !ready(t, byLocal) {
				continue
			}
			if r.startGraphTask(ctx, gr, t, byLocal, events) {
				inflight++
			}
		}
		if inflight == 0 {
			gr.mu.Lock()
			fresh, err := store.Tasks(context.WithoutCancel(ctx), gr.id)
			again := err == nil && !stopped && anyReady(fresh)
			if !again {
				gr.driving = false
			}
			gr.mu.Unlock()
			if !again {
				r.finishGraph(ctx, gr, background)
				return
			}
			continue
		}
		done := ctx.Done()
		if stopped {
			done = nil
		}
		select {
		case <-events:
			inflight--
		case <-gr.wake:
		case <-done:
		}
	}
}

func anyReady(tasks []TeamTask) bool {
	byLocal := map[string]TeamTask{}
	for _, t := range tasks {
		byLocal[t.LocalID] = t
	}
	for _, t := range tasks {
		if ready(t, byLocal) {
			return true
		}
	}
	return false
}

// startGraphTask opens the task's board record, marks the task running and runs the member in the background.
// It reports whether the task was started (it is not when the graph was stopped meanwhile).
func (r *Runner) startGraphTask(ctx context.Context, gr *graphRun, t TeamTask, byLocal map[string]TeamTask, events chan<- struct{}) bool {
	profile := gr.profiles[t.LocalID]
	in := invokeSubagentInput{Title: t.Title, AgentName: t.AgentName}
	handoffID, finish := r.beginHandoff(ctx, gr.session, profile, in, t.Task)
	if handoffID == "" {
		finish(ctx, errors.New("没能记到团队看板"), "")
		_, _ = r.teamStore.EndPendingTask(context.WithoutCancel(ctx), t.ID, HandoffFailed, "没能记到团队看板")
		return false
	}
	if ok, err := r.teamStore.StartTask(ctx, t.ID, handoffID); err != nil || !ok {
		finish(ctx, context.Canceled, "")
		return false
	}
	prompt := graphTaskPrompt(t, byLocal, gr.limits.resultRunes) + deliverablesNote(gr.deliverables[t.LocalID])
	go func() {
		defer func() { events <- struct{}{} }()
		release, err := graphSlot(ctx, gr.limits.globalSlots)
		if err != nil {
			finish(ctx, err, "")
			return
		}
		defer release()
		tctx := governance.WithSubagentDepth(ctx, gr.depth+1)
		out, pause, unfinished, err := r.runSubagentFull(tctx, gr.cfg, gr.session, profile, prompt, handoffID)
		switch {
		case err != nil:
			finish(ctx, err, "")
		case pause != nil:
			r.markHandoffWaiting(ctx, handoffID, SubagentWaitingNote(*pause))
		case unfinished:
			finish(ctx, errors.New("成员停在需要批准的操作上，现在没有人能批准，任务没有完成"), "")
		default:
			finish(ctx, nil, out)
		}
	}()
	return true
}

// graphTaskPrompt is the task's text with the results of what it depends on.
func graphTaskPrompt(t TeamTask, byLocal map[string]TeamTask, resultRunes int) string {
	if len(t.DependsOn) == 0 {
		return t.Task
	}
	var b strings.Builder
	b.WriteString(t.Task)
	b.WriteString("\n\n[上游任务的结果]（你的任务依赖它们，请在此基础上做）")
	for _, d := range t.DependsOn {
		up := byLocal[d]
		fmt.Fprintf(&b, "\n\n## %s「%s」%s\n%s", d, up.Title, up.AgentName, clipRunes(strings.TrimSpace(up.Result), resultRunes))
	}
	return b.String()
}

// finishGraph settles the graph's status once nothing can move, and tells the host when the graph went on after
// the manager's call had returned.
func (r *Runner) finishGraph(ctx context.Context, gr *graphRun, background bool) {
	status := r.settleRun(context.WithoutCancel(ctx), gr.id)
	if status != GraphWaiting {
		forgetGraph(gr.id)
	}
	if background && status != GraphWaiting && r.graphDone != nil {
		if rep, err := r.graphReport(context.WithoutCancel(ctx), gr.id); err == nil {
			r.graphDone(gr.base, rep)
		}
	}
}

// settleRun writes a graph's status from its tasks once none is working: waiting when one waits for the person,
// else done, failed (some task failed) or canceled. It returns the status.
func (r *Runner) settleRun(ctx context.Context, runID string) string {
	tasks, _ := r.teamStore.Tasks(ctx, runID)
	var status string
	switch {
	case countStatus(tasks, HandoffWaiting) > 0:
		status = GraphWaiting
	case countStatus(tasks, HandoffDone) == len(tasks):
		status = HandoffDone
	case countStatus(tasks, HandoffFailed) > 0:
		status = HandoffFailed
	default:
		status = HandoffCanceled
	}
	summary := fmt.Sprintf("%d 完成，%d 失败，%d 取消，%d 跳过，%d 等你批准", countStatus(tasks, HandoffDone), countStatus(tasks, HandoffFailed),
		countStatus(tasks, HandoffCanceled), countStatus(tasks, TaskSkipped), countStatus(tasks, HandoffWaiting))
	_ = r.teamStore.SetRunStatus(ctx, runID, status, summary)
	return status
}

// SettleIdleGraph closes a graph nothing is scheduling (the scheduler lost it) once none of its tasks is working
// or waiting; one that still has such a task is left as it is.
func (r *Runner) SettleIdleGraph(ctx context.Context, runID string) {
	if lookupGraph(runID) != nil {
		return
	}
	tasks, _ := r.teamStore.Tasks(ctx, runID)
	if countStatus(tasks, HandoffRunning) == 0 {
		r.settleRun(ctx, runID)
	}
}

// endDriving closes a graph the scheduler cannot go on with.
func (r *Runner) endDriving(gr *graphRun, why, status string) {
	gr.mu.Lock()
	gr.driving = false
	gr.mu.Unlock()
	_ = r.teamStore.SetRunStatus(context.Background(), gr.id, status, why)
	forgetGraph(gr.id)
}

// CancelTaskGraph stops a graph: tasks that have not started are canceled and the scheduler is woken to settle it.
// Tasks being worked on or waiting for the person are the caller's to stop (by their board records), since that
// takes the host's pending-run bookkeeping.
func (r *Runner) CancelTaskGraph(ctx context.Context, runID string) ([]TeamTask, error) {
	tasks, err := r.teamStore.Tasks(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, t := range tasks {
		_, _ = r.teamStore.EndPendingTask(ctx, t.ID, HandoffCanceled, "用户取消了这张任务图，这项任务没有开始")
	}
	if !r.ContinueGraph(runID) {
		r.SettleIdleGraph(ctx, runID)
	}
	return tasks, nil
}

// graphReportText is what the manager reads: a JSON line naming the graph, then each task's outcome, then what to
// do about it.
func graphReportText(rep GraphReport, resultRunes int) string {
	var b strings.Builder
	head, _ := json.Marshal(map[string]string{"kind": "task_graph", "run_id": rep.Run.ID, "status": rep.Run.Status})
	fmt.Fprintf(&b, "%s\n任务图 %s：%s（%s）\n", head, rep.Run.ID, graphStatusWords(rep.Run.Status), rep.Run.Summary)
	for _, t := range rep.Tasks {
		fmt.Fprintf(&b, "\n- [%s] %s「%s」%s", t.Status, t.LocalID, t.Title, t.AgentName)
		if len(t.DependsOn) > 0 {
			fmt.Fprintf(&b, "（依赖 %s）", strings.Join(t.DependsOn, "、"))
		}
		if res := strings.TrimSpace(t.Result); res != "" {
			fmt.Fprintf(&b, "\n  %s", strings.ReplaceAll(clipRunes(res, resultRunes), "\n", "\n  "))
		}
	}
	switch rep.Run.Status {
	case GraphWaiting:
		b.WriteString("\n\n有任务停在等用户批准的地方，被它挡住的任务没有开始。不要重新提交这张图，也不要把这些任务另派别人；告诉用户有哪几项在等批准。用户批准后任务图会在后台继续，全部结束时会有一条系统记录，之后可用 get_task_graph 取回完整结果。")
	case HandoffDone:
		b.WriteString("\n\n全部完成。请据上面各任务的结果向用户汇总。")
	default:
		b.WriteString("\n\n没有全部完成。请如实告诉用户哪些做完了、哪些没做、为什么；不要把没做的说成做完了，也不要不问用户就整张图重新提交。")
	}
	return b.String()
}

func graphStatusWords(status string) string {
	switch status {
	case GraphRunning:
		return "进行中"
	case GraphWaiting:
		return "部分完成，有任务在等用户批准"
	case HandoffDone:
		return "全部完成"
	case HandoffFailed:
		return "有任务失败"
	case HandoffCanceled:
		return "已取消"
	}
	return status
}

// GraphReportText renders a report for a conversation or the manager.
func GraphReportText(rep GraphReport) string {
	return graphReportText(rep, loadGraphLimits().resultRunes)
}
