package agent

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// A task template is a task graph the team keeps for reuse: a production deployment runs the same pipeline every
// day (fetch numbers, draft the report, review, send), and planning it afresh each morning costs tokens, time,
// and — worse — variance: some days a step is forgotten or ordered wrong. The template freezes the shape; a run
// only fills in what the day changes (the date, the dataset snapshot) and hands it to the same graph engine.

// TaskTemplate is the stored shape. Task texts may carry {{variables}}; the automatic ones (date, time, weekday,
// datetime) are always available, the rest come from the run's vars.
type TaskTemplate struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Goal        string     `json:"goal"`
	Tasks       []TaskSpec `json:"tasks"`
	CreatedAt   int64      `json:"created_at"`
	UpdatedAt   int64      `json:"updated_at"`
}

var templateNamePattern = regexp.MustCompile(`^[\p{Han}A-Za-z0-9_-]{1,40}$`)

var templateVarPattern = regexp.MustCompile(`\{\{([\pL\pN_.]+)\}\}`)

// automaticVars are filled from the clock at instantiation; a run var of the same name wins over them.
func automaticVars(now time.Time) map[string]string {
	weekdays := []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
	return map[string]string{
		"date":     now.Format("2006-01-02"),
		"time":     now.Format("15:04"),
		"datetime": now.Format("2006-01-02 15:04"),
		"weekday":  weekdays[now.Weekday()],
		"year":     now.Format("2006"),
		"month":    now.Format("01"),
		"day":      now.Format("02"),
	}
}

// substituteVars replaces every {{name}} in s. Automatics come from now, vars override them; a variable neither
// side knows is an error — silently leaving a hole in a task text is how a member gets asked nonsense.
func substituteVars(s string, vars map[string]string) (string, error) {
	var missing []string
	out := templateVarPattern.ReplaceAllStringFunc(s, func(m string) string {
		key := templateVarPattern.FindStringSubmatch(m)[1]
		v, ok := vars[key]
		if !ok {
			missing = append(missing, key)
			return m
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("模板变量 %s 没有值；实例化时用 vars 提供", strings.Join(missing, "、"))
	}
	return out, nil
}

// templateVars collects the variable names a template actually uses, minus the automatic ones: these are what
// the caller must supply.
func templateVars(t *TaskTemplate) []string {
	seen := map[string]bool{}
	vars := []string{}
	auto := automaticVars(time.Now())
	collect := func(s string) {
		for _, m := range templateVarPattern.FindAllStringSubmatch(s, -1) {
			key := m[1]
			if _, isAuto := auto[key]; isAuto || seen[key] {
				continue
			}
			seen[key] = true
			vars = append(vars, key)
		}
	}
	collect(t.Goal)
	for _, task := range t.Tasks {
		collect(task.Task)
		collect(task.Title)
	}
	return vars
}

// instantiate renders a template into concrete specs: every text field substituted, then the same validation a
// hand-written graph goes through.
func instantiateTemplate(t *TaskTemplate, vars map[string]string, now time.Time, maxTasks int) (string, []TaskSpec, error) {
	if t == nil {
		return "", nil, fmt.Errorf("模板不存在")
	}
	merged := automaticVars(now)
	for k, v := range vars {
		merged[k] = v
	}
	goal, err := substituteVars(t.Goal, merged)
	if err != nil {
		return "", nil, err
	}
	specs := make([]TaskSpec, len(t.Tasks))
	for i, task := range t.Tasks {
		spec := task
		if spec.Title, err = substituteVars(task.Title, merged); err != nil {
			return "", nil, fmt.Errorf("任务「%s」标题：%v", task.ID, err)
		}
		if spec.Task, err = substituteVars(task.Task, merged); err != nil {
			return "", nil, fmt.Errorf("任务「%s」内容：%v", task.ID, err)
		}
		specs[i] = spec
	}
	if err := validateTaskGraph(specs, maxTasks); err != nil {
		return "", nil, fmt.Errorf("模板「%s」实例化后不合法：%v", t.Name, err)
	}
	return goal, specs, nil
}
