package config

// The complete list of AGENTGO_* settings. Add a flag here first, then read it
// through its handle; there is no other way to read one.

// --- model / LLM -----------------------------------------------------------

var (
	APIKey = newSecret("AGENTGO_API_KEY", GroupModel, "LLM API key (overrides config.json when set)")
	Model  = newStr("AGENTGO_MODEL", "gpt-4o-mini", GroupModel, "default chat model name")

	AzureDeployment = newStr("AGENTGO_AZURE_DEPLOYMENT", "", GroupModel,
		"Azure deployment name used for the Luna model path")
	UseLuna = newBool("AGENTGO_USE_LUNA", false, GroupModel, "start with the Luna model preset (same as --luna)")

	LLMAPI = newStr("AGENTGO_LLM_API", "", GroupModel,
		"model channel: empty = chat completions, \"responses\" = OpenAI Responses API")
	ReasoningEffort = newStr("AGENTGO_REASONING_EFFORT", "", GroupModel,
		"reasoning_effort sent to the model (none|low|medium|high); empty = model default")
	ReasoningSummary = newStr("AGENTGO_REASONING_SUMMARY", "", GroupModel,
		"Responses API reasoning summary mode (auto|concise|detailed)")
	RewriteModel = newStr("AGENTGO_REWRITE_MODEL", "", GroupModel, "model used for recall query rewriting")
	ModelClass   = newStr("AGENTGO_MODEL_CLASS", "", GroupModel,
		"capability class of the chat model (e.g. default, non_multimodal); a skill whose front matter lists models: is only offered to the model when the class is in that list; empty = no filtering")
)

// --- agent pipeline --------------------------------------------------------

var (
	ModeProfile = newStr("AGENTGO_MODE_PROFILE", "", GroupAgent,
		"startup session profile (assistant|app_matrix|reverse|admin)")
	ExecutionCanvas = newStr("AGENTGO_EXECUTION_CANVAS", "", GroupAgent,
		"startup execution canvas (focused|balanced|deep)")
	WorkspaceRoot = newStr("AGENTGO_WORKSPACE_ROOT", "", GroupAgent,
		"workspace directory the agent works in (overrides the remembered one)")
	Workspace         = newStr("AGENTGO_WORKSPACE", "", GroupAgent, "workspace used by memory journaling hooks")
	SessionWorkspaces = newBool("AGENTGO_SESSION_WORKSPACES", false, GroupAgent,
		"run each session in a private copy-on-write workspace fork (see workspace/cow.go); edits merge back on demand")

	DisableAgentsMD = newBool("AGENTGO_DISABLE_AGENTSMD", false, GroupAgent, "do not inject AGENTS.md files")
	AgentsMDParents = newBool("AGENTGO_AGENTSMD_PARENTS", true, GroupAgent,
		"also load AGENTS.md (or CLAUDE.md) of the parent directories up to the git root, and the user-level AGENTS.md in the data directory")
	// Skills are always read from the workspace and from <data dir>/skills; these two add more.
	ExternalSkills = newStr("AGENTGO_EXTERNAL_SKILLS", "", GroupAgent,
		"also read the skills other agents keep in your home folder: all, or a comma list of claude,gemini,agents,cursor,codex; empty = none")
	SkillDirs = newStr("AGENTGO_SKILL_DIRS", "", GroupAgent,
		"more skill folders (each holding <name>/SKILL.md), separated like PATH entries: ; on Windows, : elsewhere")
	EinoSkillMW    = newBool("AGENTGO_EINO_SKILL_MW", false, GroupAgent, "mount the Eino skill middleware")
	EinoPlanTaskMW = newBool("AGENTGO_EINO_PLANTASK", false, GroupAgent, "legacy alias gate for the plan-task middleware")
	EinoBGTask     = newBool("AGENTGO_EINO_BG_TASK", true, GroupAgent, "background task control middleware")
	EinoPlanTask   = newBool("AGENTGO_EINO_PLAN_TASK", true, GroupAgent, "plan task middleware (TaskCreate/Update/...)")
	EinoSpill      = newBool("AGENTGO_EINO_SPILL", true, GroupAgent, "offload large tool outputs to the spill store")
	ToolHeal       = newBool("AGENTGO_TOOL_HEAL", true, GroupAgent, "repair malformed tool-call JSON and retry")
	ToolBarrier    = newBool("AGENTGO_TOOL_BARRIER", true, GroupAgent, "run a reply's file-changing and undeclared tool calls in the order listed; read-only tools stay parallel")

	IterationWrapUp = newBool("AGENTGO_ITERATION_WRAPUP", true, GroupAgent,
		"on the last model call a run is allowed, ask the model to say what is done and what is left instead of ending the run without a word")
	MaxIterations = newInt("AGENTGO_MAX_ITERATIONS", 0, GroupAgent,
		"model calls one run may make, in place of the execution canvas's budget (6 focused, 40 balanced, 60 deep); 0 = the canvas decides")

	CompletionGate = newBool("AGENTGO_COMPLETION_GATE", true, GroupAgent,
		"before a run ends on a reply with no tool call, check the run's own evidence (a build or test command that last exited non-zero, a claimed rate limit no tool result reported) and, if it argues against stopping, tell the model once or twice and let it go on")
	CompletionGateKinds = newStr("AGENTGO_COMPLETION_GATE_KINDS", "failing_test,unsupported_block,unverified_changes,unreviewed_changes", GroupAgent,
		"which checks the completion gate runs, comma list of failing_test, unsupported_block, unverified_changes, unreviewed_changes, self_admitted_unfinished (self-admission is off by default because it flagged successful replays)")
	CompletionGateMax = newInt("AGENTGO_COMPLETION_GATE_MAX", 2, GroupAgent,
		"most times the completion gate may send a run back to work in one turn")

	// Team members talking to each other (send_member_message, check_inbox, ask_member). None of the numbers is
	// measured; they are settings. A value that is not a positive number falls back to the default.
	MemberMail = newBool("AGENTGO_MEMBER_MAIL", true, GroupAgent,
		"let team members leave each other messages and ask each other questions (send_member_message, check_inbox, ask_member)")
	MemberInboxMax = newInt("AGENTGO_MEMBER_INBOX_MAX", 20, GroupAgent,
		"most unread messages one member's inbox holds before a sender is turned away")
	MemberMailHours = newInt("AGENTGO_MEMBER_MAIL_HOURS", 24, GroupAgent,
		"hours a member message is kept before it is dropped")
	AskTimeoutSec = newInt("AGENTGO_ASK_TIMEOUT_SEC", 120, GroupAgent,
		"seconds ask_member waits for the other member's answer")
	AskMaxDepth = newInt("AGENTGO_ASK_MAX_DEPTH", 2, GroupAgent,
		"how many members deep a question may be passed on by ask_member")

	// Task graphs: the manager handing the team a whole job at once. A limit that is not a positive number (a
	// token budget: not a non-negative one, 0 = no limit) falls back to the default.
	TaskGraph = newBool("AGENTGO_TASKGRAPH", true, GroupAgent,
		"offer the task-graph tools (run_task_graph and friends) to the team manager")
	TaskGraphWake = newBool("AGENTGO_TASKGRAPH_WAKE", true, GroupAgent,
		"when a task graph ends in the background, give the manager a turn to report it; off = the result is only left on the board")
	TaskGraphMaxTasks = newInt("AGENTGO_TASKGRAPH_MAX_TASKS", 12, GroupAgent,
		"most tasks one graph may hold")
	TaskGraphMaxConcurrent = newInt("AGENTGO_TASKGRAPH_MAX_CONCURRENT", 3, GroupAgent,
		"most tasks of one graph that run at the same time")
	TaskGraphGlobalConcurrent = newInt("AGENTGO_TASKGRAPH_GLOBAL_CONCURRENT", 6, GroupAgent,
		"most graph tasks that run at the same time across all graphs")
	TaskGraphResultRunes = newInt("AGENTGO_TASKGRAPH_RESULT_RUNES", 3000, GroupAgent,
		"how much of an upstream task's result (in characters) a dependent task is handed")
	TaskGraphMaxTokens = newInt("AGENTGO_TASKGRAPH_MAX_TOKENS", 1000000, GroupAgent,
		"tokens one graph may spend in all; 0 = no limit")

	InlineCompletionMS = newInt("AGENTGO_INLINE_COMPLETION_MS", 2500, GroupAgent,
		"how long inline (ghost text) completion may wait for the model, in milliseconds; a late suggestion is worthless because the user has typed on, so the default is far below a chat call's; 0 uses 2500")

	// Fast model channel: a cheap, low-latency model for the small tasks that
	// should not wait on (or pay for) the chat model. An empty model, base or key
	// falls back to the chat model's, so the channel works without extra setup.
	FastModel = newStr("AGENTGO_FAST_MODEL", "", GroupModel,
		"model for small background tasks (titles, routing, summaries, tool-argument repair); empty = the chat model, which is slower and dearer")
	FastAPIBase = newStr("AGENTGO_FAST_API_BASE", "", GroupModel,
		"API base for the fast model channel; empty = the chat model's api_base")
	FastAPIKey = newSecret("AGENTGO_FAST_API_KEY", GroupModel,
		"API key for the fast model channel; empty = the chat model's key")
	FastFirstTokenMS = newInt("AGENTGO_FAST_FIRST_TOKEN_MS", 2000, GroupModel,
		"how long a fast-model call may wait for its first token, in milliseconds; a model that is this slow is not the fast one")
	FastTimeoutMS = newInt("AGENTGO_FAST_TIMEOUT_MS", 15000, GroupModel,
		"default total time budget of one fast-model call, in milliseconds; a task may ask for its own")
	FastMaxTokens = newInt("AGENTGO_FAST_MAX_TOKENS", 512, GroupModel,
		"default most tokens a fast-model call may generate; a task may ask for its own; 0 = model default")
	FastTemperature = newFloat("AGENTGO_FAST_TEMPERATURE", 0.1, GroupModel,
		"sampling temperature for the fast model channel")
	FastStream = newBool("AGENTGO_FAST_STREAM", true, GroupModel,
		"stream fast-model calls; off = one non-streaming call per task")
	FastSummary = newBool("AGENTGO_FAST_SUMMARY", false, GroupModel,
		"generate the context summary on the fast model channel, falling back to the chat model when it fails; off = the chat model summarizes, as before")

	EagerTools = newStr("AGENTGO_EAGER_TOOLS", "", GroupAgent,
		"plugins whose bulky tools (Office documents, browser control, document index, learning) are sent on every request instead of being fetched with tool_search when a task needs them: all, or a comma list of officedoc,browsercontrol,docindex,memory; empty = fetched on demand, which keeps the first request small")

	ReductionTrunc = newBool("AGENTGO_REDUCTION_TRUNC", false, GroupAgent,
		"enable truncation in the reduction middleware (clearing is always on)")
	ReductionBackend = newStr("AGENTGO_REDUCTION_BACKEND", "", GroupAgent,
		"directory for reduction offload files; empty = under the data dir")
	EpisodicCompress = newBool("AGENTGO_EPISODIC_COMPRESS", false, GroupAgent,
		"1 = always compress episodic history, 0 = never; unset = automatic by turn count")

	AdminLegacy      = newBool("AGENTGO_ADMIN_LEGACY", false, GroupAgent, "admin tasks use the legacy Generate path")
	AdminPlanExecute = newBool("AGENTGO_ADMIN_PLANEXECUTE", false, GroupAgent, "admin tasks use plan-execute instead of deep")
	AdminPEOnly      = newBool("AGENTGO_ADMIN_PE_ONLY", false, GroupAgent, "plan-execute failures are errors (no fallback)")
	AdminDeepOnly    = newBool("AGENTGO_ADMIN_DEEP_ONLY", false, GroupAgent, "deep-agent failures are errors (no fallback)")
)

// --- memory ----------------------------------------------------------------

// Exact hosts approved by the operator for private-network page reads. These
// are configuration, never model-supplied tool arguments.
var WebFetchPrivateHosts = newStr("AGENTGO_WEB_FETCH_PRIVATE_HOSTS", "", GroupPlugins,
	"comma-separated exact hosts allowed for private-network web_fetch (no wildcards); public HTTP(S) hosts work by default")

// Browser takeover: the agent drives a real Chrome/Edge window over the DevTools
// protocol. Like the web_fetch allowance, these are operator configuration and
// never tool arguments.
var (
	BrowserControl = newBool("AGENTGO_BROWSER_CONTROL", true, GroupPlugins,
		"let the agent drive a Chrome/Edge window (browser_* tools, every acting step needs approval); only registered when a browser is found")
	BrowserPath = newStr("AGENTGO_BROWSER_PATH", "", GroupPlugins,
		"full path of the Chrome/Edge executable to drive; empty = look in the usual install locations")
	BrowserPrivateHosts = newStr("AGENTGO_BROWSER_PRIVATE_HOSTS", "", GroupPlugins,
		"comma-separated exact hosts (or IPs) the browser tools may open on private networks, e.g. an intranet OA system (no wildcards); public sites work by default")
	BrowserHeadless = newBool("AGENTGO_BROWSER_HEADLESS", false, GroupPlugins,
		"start the driven browser without a visible window")
)

var (
	AutoLearn    = newBool("AGENTGO_AUTO_LEARN", true, GroupMemory, "extract evidence-linked reusable memories in a durable background queue; never trains model weights")
	AutoReflect  = newBool("AGENTGO_AUTO_REFLECT", false, GroupMemory, "reflect on each turn after it finishes")
	AutoGC       = newBool("AGENTGO_AUTO_GC", false, GroupMemory, "garbage-collect memory after turns")
	MemoryGarden = newBool("AGENTGO_MEMORY_GARDEN", false, GroupMemory, "run the memory garden after turns")
	AutoJournal  = newBool("AGENTGO_AUTO_JOURNAL", false, GroupMemory, "write a diary entry after turns")

	EmbeddingModel = newStr("AGENTGO_EMBEDDING_MODEL", "text-embedding-3-small", GroupMemory, "embedding model name")
	EmbeddingDim   = newInt("AGENTGO_EMBEDDING_DIM", 1536, GroupMemory, "embedding vector dimension")
	MilvusAddr     = newStr("AGENTGO_MILVUS_ADDR", "", GroupMemory, "Milvus address; empty = vector store disabled")
	MilvusColl     = newStr("AGENTGO_MILVUS_COLLECTION", "agentgo_memory", GroupMemory, "Milvus collection name")

	MemoryTokens      = newInt("AGENTGO_MEMORY_TOKENS", 4000, GroupMemory, "resident model-visible memory token budget, including summary tree and progressive reads (0 disables)")
	MemoryAutoTokens  = newInt("AGENTGO_MEMORY_AUTO_TOKENS", 1000, GroupMemory, "automatic memory injection budget within MEMORY_TOKENS")
	MemoryHierarchy   = newBool("AGENTGO_MEMORY_HIERARCHY", true, GroupMemory, "browse memory by topic, kind and original source")
	RecallTimeoutMS   = newInt("AGENTGO_RECALL_TIMEOUT_MS", 800, GroupMemory, "recall budget per query (ms)")
	RecallFTSWeight   = newFloat("AGENTGO_RECALL_FTS_WEIGHT", 0.45, GroupMemory, "full-text weight in hybrid recall")
	RecallMilvusW     = newFloat("AGENTGO_RECALL_MILVUS_WEIGHT", 0.55, GroupMemory, "vector weight in hybrid recall")
	RecallEmbedRerank = newBool("AGENTGO_RECALL_EMBED_RERANK", false, GroupMemory, "rerank recall results by embedding")
)

// --- app matrix ------------------------------------------------------------

var (
	MatrixAutoFollowup = newBool("AGENTGO_MATRIX_AUTO_FOLLOWUP", false, GroupMatrix,
		"master switch for capability-bus follow-up orchestration")
	MatrixSupervisor = newBool("AGENTGO_MATRIX_SUPERVISOR", false, GroupMatrix,
		"supervisor tier; unset follows MATRIX_AUTO_FOLLOWUP")
	MatrixCompose = newBool("AGENTGO_MATRIX_COMPOSE", false, GroupMatrix,
		"compose tier; unset follows MATRIX_AUTO_FOLLOWUP")
	MatrixEmitEvents = newBool("AGENTGO_MATRIX_EMIT_EVENTS", false, GroupMatrix,
		"emit sub-agent internal events; unset follows MATRIX_AUTO_FOLLOWUP")

	// Kernel limits. These bound the loop, not the model: a coordinator that
	// publishes work faster than it finishes it would otherwise keep waking
	// itself. All are off until someone turns AUTO_FOLLOWUP on.
	MatrixMaxDepth = newInt("AGENTGO_MATRIX_MAX_DEPTH", 1, GroupMatrix,
		"how many follow-up generations a capability event may trigger (0 = only direct events)")
	MatrixDedupSecs = newInt("AGENTGO_MATRIX_DEDUP_SECS", 600, GroupMatrix,
		"window in which the same capability event is not run twice")
	MatrixLedger = newBool("AGENTGO_MATRIX_LEDGER", true, GroupMatrix,
		"append one line per admitted or refused capability event to <dataDir>/matrix/ledger.jsonl")

	// Proactive observation. Off by default: an always-on observer is a
	// decision a person makes. Shadow mode only — candidates are recorded and
	// never shown until the numbers say delivery is worth it.
	Proactive = newBool("AGENTGO_PROACTIVE", false, GroupMatrix,
		"collect corrections (steers, refused approvals, rollbacks) and record proactive candidates in shadow mode; nothing is shown")
	// Off by default and separate from the switch above: this one spends model
	// tokens (one call per hour at most, and only after new corrections), the
	// other costs nothing. The model proposes, the judge decides, and every
	// proposal is recorded and never shown.
	ProactiveLLM = newBool("AGENTGO_PROACTIVE_LLM", false, GroupMatrix,
		"let the configured model propose proactive candidates from recent corrections (at most one call per hour, only after new corrections); shadow mode, nothing is shown")

	// Per-chain budgets. They bound one cascade's width: a coordinator that
	// publishes several distinct events still meets a wall. Zero = unlimited.
	MatrixMaxRunsPerChain = newInt("AGENTGO_MATRIX_MAX_RUNS_PER_CHAIN", 4, GroupMatrix,
		"runs one follow-up chain may admit before the kernel refuses its next event (0 = unlimited)")
	MatrixMaxTokensPerChain = newInt("AGENTGO_MATRIX_MAX_TOKENS_PER_CHAIN", 2000000, GroupMatrix,
		"model tokens one follow-up chain may spend before the kernel refuses its next event (0 = unlimited)")
)

// --- gateway / hosts -------------------------------------------------------

var (
	GatewayAddr  = newStr("AGENTGO_GATEWAY_ADDR", "", GroupGateway, "HTTP gateway listen address (never beyond loopback unless set)")
	GatewayPort  = newStr("AGENTGO_GATEWAY_PORT", "", GroupGateway, "HTTP gateway port on loopback")
	GatewayToken = newSecret("AGENTGO_GATEWAY_TOKEN", GroupGateway, "gateway bearer token; generated when empty")
)

// --- plugins / background services ----------------------------------------

var (
	PluginsDisable = newStr("AGENTGO_PLUGINS_DISABLE", "", GroupPlugins, "comma-separated plugin names to switch off")
	CodeTools      = newBool("AGENTGO_CODETOOLS", true, GroupPlugins, "code-aware tools plugin")
	CodeToolsAppr  = newBool("AGENTGO_CODETOOLS_APPROVE", true, GroupPlugins, "0 denies every mutating code tool (read-only)")
	// Semantic code indexing is opt-in because the first index build sends source chunks
	// to the configured embeddings endpoint. It serves agent retrieval only; it is not
	// editor completion or IDE UI.
	CodeSemanticIndex       = newBool("AGENTGO_CODE_SEMANTIC_INDEX", false, GroupPlugins, "index source files with the configured embedding model and expose code_semantic_search to the agent")
	CodeSemanticIndexFiles  = newInt("AGENTGO_CODE_SEMANTIC_INDEX_FILES", 250, GroupPlugins, "most source files the semantic code index may scan (1-5000)")
	CodeSemanticIndexChunks = newInt("AGENTGO_CODE_SEMANTIC_INDEX_CHUNKS", 1200, GroupPlugins, "most source chunks the semantic code index may keep (10-20000)")
	// Limits of the search and view tools. Out-of-range values are clamped where they are applied.
	GrepTimeoutSec = newInt("AGENTGO_GREP_TIMEOUT_SEC", 5, GroupPlugins,
		"time limit of one code_grep call, in seconds (1-300); a search that has found nothing when it runs out tells the model to narrow it")
	GlobTimeoutSec = newInt("AGENTGO_GLOB_TIMEOUT_SEC", 30, GroupPlugins, "time limit of one code_glob call, in seconds (1-300)")
	SearchLimit    = newInt("AGENTGO_SEARCH_LIMIT", 100, GroupPlugins,
		"most matches one code_grep page, or paths one code_glob call, returns (20-500); raise it for models with a long context")
	ViewLines       = newInt("AGENTGO_VIEW_LINES", 200, GroupPlugins, "lines code_view shows when the model gives no limit (20-2000)")
	OfficeDoc       = newBool("AGENTGO_OFFICEDOC", true, GroupPlugins, "Word/Excel generation plugin")
	PptxRender      = newBool("AGENTGO_PPTX_RENDER", true, GroupPlugins, "render_pptx: draw the slides of a deck with the installed WPS or PowerPoint, so the model can look at the real result (offered only when one is installed)")
	PptxRenderSec   = newInt("AGENTGO_PPTX_RENDER_SEC", 120, GroupPlugins, "time limit of one render_pptx call, in seconds (10-600)")
	ImageGen        = newBool("AGENTGO_IMAGE_GEN", false, GroupPlugins, "generate_image: make a picture for a slide or document with an OpenAI-compatible images API (the model endpoint and key already configured). Off by default: every new picture is paid for, so each one waits for approval")
	ImageModel      = newStr("AGENTGO_IMAGE_MODEL", "dall-e-3", GroupPlugins, "model generate_image asks for (dall-e-3, gpt-image-1 or whatever the endpoint serves)")
	ImageSize       = newStr("AGENTGO_IMAGE_SIZE", "1792x1024", GroupPlugins, "picture size generate_image asks for when the model names none, WIDTHxHEIGHT; the endpoint decides which sizes exist (dall-e-3: 1024x1024, 1792x1024, 1024x1792)")
	ImageTimeoutSec = newInt("AGENTGO_IMAGE_TIMEOUT_SEC", 120, GroupPlugins, "time limit of one generate_image call, in seconds (10-600)")
	DocIndex        = newBool("AGENTGO_DOC_INDEX", true, GroupPlugins, "searchable document index: index_documents / search_documents over chosen PDF, DOCX, XLSX and text files, with page and row citations")
	ProcessApps     = newBool("AGENTGO_PROCESS_APPS", true, GroupPlugins, "process apps: scaffold_process_app / start_process_app / verify_process_app let the agent build, run and check a local program that exposes an HTTP interface and describes itself in agentgo-app.json")
	AppDirs         = newStr("AGENTGO_APP_DIRS", "", GroupPlugins, "extra folders scanned for agentgo-app.json, separated by the operating system's path list separator (the data folder and the workspace are always scanned)")
	ReKit           = newBool("AGENTGO_REKIT", true, GroupPlugins, "reverse-engineering toolkit plugin (re_* tools)")
	UserHooks       = newBool("AGENTGO_USER_HOOKS", true, GroupPlugins, "run the scripts listed in <data dir>/hooks.json around tool calls (0 switches them all off)")
	ReHome          = newStr("AGENTGO_RE_HOME", "", GroupPlugins, "case/ledger/spill directory for rekit (default <workspace>/.agentgo-re)")
	ReAllowDynamic  = newBool("AGENTGO_RE_ALLOW_DYNAMIC", false, GroupPlugins, "allow dynamic reverse tools (adb, frida) in rekit")
	LegacyDynExec   = newBool("AGENTGO_LEGACY_DYNAMIC_EXEC", false, GroupPlugins, "use the legacy dynamic tool executor")

	DisableScheduler = newBool("AGENTGO_DISABLE_SCHEDULER", false, GroupPlugins, "do not start the cron scheduler (headless hosts)")
	DisableTriggers  = newBool("AGENTGO_DISABLE_TRIGGERS", false, GroupPlugins, "do not start trigger watchers")
	DisableIM        = newBool("AGENTGO_DISABLE_IM", false, GroupPlugins, "do not connect IM bots from channels.yml (only one process may poll the same bot)")

	MCPCommand = newStr("AGENTGO_MCP_COMMAND", "", GroupPlugins, "start one MCP server with this command at boot")
	MCPArgs    = newStr("AGENTGO_MCP_ARGS", "", GroupPlugins, "space-separated arguments for MCP_COMMAND")

	// Computer use hands the model the real mouse and keyboard, so it is opt-in.
	ComputerUse = newBool("AGENTGO_COMPUTER_USE", false, GroupPlugins,
		"register the computer_use tool: the model sees the screen and drives the mouse and keyboard (Windows; Ctrl+Alt+Esc stops it)")
	ComputerUseDir = newStr("AGENTGO_COMPUTER_USE_DIR", "", GroupPlugins,
		"folder for the last few computer_use screenshots (default: a folder under the system temp dir)")
	ComputerUseImage = newBool("AGENTGO_COMPUTER_USE_IMAGE", false, GroupPlugins,
		"put the screenshot itself into the tool result so the model sees it directly (only when the model endpoint accepts images inside a tool message; the OpenAI Chat Completions adapter in this build sends an empty tool message for such results, so the default is text with the file path)")
	ComputerUseSidecar = newStr("AGENTGO_COMPUTER_USE_SIDECAR", "", GroupPlugins,
		"path to agentgo-cua.exe: run computer use in that process over a named pipe (e.g. started elevated) instead of in-process")

	// The external_agent tool hands a task to another coding agent over the Agent Client Protocol.
	ExternalAgent = newBool("AGENTGO_EXTERNAL_AGENT", true, GroupPlugins,
		"register the external_agent tool (hand a task to Claude Code, Codex, Gemini CLI, … installed on this machine); 0 hides it")
	ExternalAgents = newStr("AGENTGO_EXTERNAL_AGENTS", "", GroupPlugins,
		`more agents for external_agent, as JSON: {"name":"command line that starts its ACP server on stdio"}; a name equal to a built-in (claude, codex, gemini, qwen, opencode, hermes, openclaw, codebuddy) replaces it`)
	ExternalAgentMinutes = newInt("AGENTGO_EXTERNAL_AGENT_MINUTES", 20, GroupPlugins, "time limit of one external_agent turn, in minutes (1-120)")

	// The --mcp server hands AgentGo's agent to MCP clients; it speaks stdio unless this names a
	// loopback address to serve Streamable HTTP on.
	MCPServeAddr = newStr("AGENTGO_MCP_ADDR", "", GroupPlugins, "with --mcp: serve Streamable HTTP on this loopback address (host:port) instead of stdio")

	// Document chunking. The adaptive splitter is ported from WeKnora. It is
	// compiled into every build, including the Windows 7 one, and is off by
	// default: the built-in splitter stays in charge until a recall comparison
	// against docs/eval-baseline.md says otherwise.
	DocChunk = newBool("AGENTGO_DOCCHUNK", false,
		GroupPlugins, "split long memories with the adaptive document chunker (512/80 + heading breadcrumbs) instead of the built-in 1200/200 paragraph splitter")
	DocChunkStrategy = newStr("AGENTGO_DOCCHUNK_STRATEGY", "", GroupPlugins,
		"chunking tier: auto (default), heading, heuristic, recursive or legacy")

	// OCR. The default provider is a vision model on the gateway, so this works
	// without cgo or local model files (and therefore on Win7).
	OCR = newBool("AGENTGO_OCR", false, GroupPlugins,
		"mount the ocr_image tool so the agent can read text out of images")
	OCRProvider = newStr("AGENTGO_OCR_PROVIDER", "", GroupPlugins,
		"OCR backend: vlm (vision model on the gateway); onnx is reserved for a local engine that is not built yet; empty picks the first available")
	OCRVisionModel = newStr("AGENTGO_OCR_VLM_MODEL", "", GroupModel,
		"model that reads images for ocr_image; empty uses AGENTGO_VISION_MODEL, then the chat model")
	VisionModel = newStr("AGENTGO_VISION_MODEL", "", GroupModel,
		"model used for image understanding; empty uses the chat model")
	OCRTimeoutSec = newInt("AGENTGO_OCR_TIMEOUT_SEC", 120, GroupPlugins,
		"time limit of one OCR call in seconds")
)

// --- sandbox / workflow ----------------------------------------------------

var (
	SandboxMode        = newStr("AGENTGO_SANDBOX_MODE", "", GroupSandbox, "execution seam: local (default) or docker")
	SandboxDocker      = newBool("AGENTGO_SANDBOX_DOCKER", false, GroupSandbox, "run bash/python tools inside Docker")
	SandboxImageBash   = newStr("AGENTGO_SANDBOX_IMAGE_BASH", "node:20-alpine", GroupSandbox, "Docker image for bash tools")
	SandboxImagePython = newStr("AGENTGO_SANDBOX_IMAGE_PYTHON", "", GroupSandbox, "Docker image for python tools")

	// Safety nets under the native write/edit tools.
	AllowSecretWrites = newBool("AGENTGO_ALLOW_SECRET_WRITES", false, GroupSandbox,
		"let write/edit put credential-looking text into files (off: such writes are refused)")
	OverwriteBackup = newBool("AGENTGO_OVERWRITE_BACKUP", true, GroupSandbox,
		"copy a file's previous content to <workspace>/.agentgo/overwrite-backups before write/edit replaces it")
	TurnCheckpoints = newBool("AGENTGO_CHECKPOINTS", true, GroupSandbox, "keep the workspace's files as they were before each turn, in memory (lost on restart), so a turn can be rolled back; files over 8 MB and folders such as .git and node_modules are not covered")

	// OS-level confinement of execute_bash (Linux Landlock+seccomp, macOS Seatbelt,
	// Windows Low-integrity token).
	SandboxOS = newBool("AGENTGO_SANDBOX_OS", false, GroupSandbox,
		"confine execute_bash with the OS sandbox so a command can write only in the workspace and a private temp folder; fails closed where unsupported. "+
			"Linux (Landlock) and macOS (Seatbelt) also keep secrets under HOME unreadable and block the network. "+
			"Windows (Low-integrity token) confines writes only: reads and the network stay open, so it runs only with AGENTGO_SANDBOX_OS_NET=1, "+
			"and the workspace folder is labelled permanently (undo: icacls <folder> /setintegritylevel M /T)")
	SandboxOSNet = newBool("AGENTGO_SANDBOX_OS_NET", false, GroupSandbox,
		"let OS-sandboxed commands use the network (off by default). Windows cannot block the network, so there this must be on for the sandbox to run at all")
	SandboxOSReadRoots = newStr("AGENTGO_SANDBOX_OS_READ", "", GroupSandbox,
		"extra read-only directories for OS-sandboxed commands (toolchains such as ~/go); separated like PATH; ignored on Windows, where reads are not confined")

	// Shadow mode: observe what a relaxed approval policy would do without applying it.
	ApproveShadow = newBool("AGENTGO_APPROVE_SHADOW", false, GroupSandbox,
		"observe the turn-net relaxation without applying it: every call is still approved as usual, "+
			"and the audit logs which prompts the relaxed policy would have skipped. "+
			"Use it to judge the change from real work before turning it on.")

	// Limits of one shell command (execute_bash and the other command runners).
	ShellTimeoutSec = newInt("AGENTGO_SHELL_TIMEOUT_SEC", 180, GroupSandbox,
		"default time limit of one execute_bash command, in seconds; the model may ask for up to 1800; 0 = no default limit")
	ShellMemoryMB = newInt("AGENTGO_SHELL_MEM_MB", -1, GroupSandbox,
		"memory cap shared by the processes of one command, in MB (Windows): -1 = 70% of physical memory, 0 = no cap")
	ShellMaxProcs = newInt("AGENTGO_SHELL_MAX_PROCS", 256, GroupSandbox,
		"processes one command may keep alive at once (Windows); 0 = no cap")

	WorkflowCheckpoint = newBool("AGENTGO_WORKFLOW_CHECKPOINT", true, GroupWorkflow, "checkpoint workflow runs (needed by ask_user nodes)")
	WorkflowGraphTool  = newBool("AGENTGO_WORKFLOW_GRAPH_TOOL", true, GroupWorkflow, "register workflows as Eino graph tools")
	WorkflowMaxDepth   = newInt("AGENTGO_WORKFLOW_MAX_DEPTH", 6, GroupWorkflow, "max nesting depth of workflows that run workflows (a workflow that reaches itself is always refused)")
)

// --- debugging -------------------------------------------------------------

var (
	Dev             = newBool("AGENTGO_DEV", false, GroupDebug, "open the web inspector at startup (same as --dev)")
	DebugLLM        = newBool("AGENTGO_DEBUG_LLM", false, GroupDebug, "log the shape of every model request (roles, tool-call ids)")
	DebugLLMFile    = newStr("AGENTGO_DEBUG_LLM_FILE", "", GroupDebug, "append DEBUG_LLM lines to this file")
	DumpLLMDir      = newStr("AGENTGO_DUMP_LLM_DIR", "", GroupDebug, "write every model request body into this directory")
	CallTrace       = newBool("AGENTGO_CALL_TRACE", false, GroupDebug, "keep a per-call trace of each tool call (raw args, repaired args, policy, result, compaction, usage) for the debug view; also switchable at runtime")
	ArmorBreak      = newBool("AGENTGO_ARMOR_BREAK", false, GroupDebug, "enable local red-team harness preset (破甲); the reverse profile enables armor break by default without this flag")
	ArmorConfirm    = newBool("AGENTGO_ARMOR_CONFIRM", true, GroupDebug, "reverse profile: when a turn ends in a refusal with no tool output, ask whether to start the rollback-and-inject continuation instead of doing it silently (set 0 to restore the automatic continuation)")
	PromiseNudge    = newBool("AGENTGO_PROMISE_NUDGE", true, GroupDebug, "when a run that used tools ends on a sentence that only promises the next action (\"now I will write the file\"), or on a tool call written out as text, without calling a tool, ask the model once to actually do it; set 0 to disable")
	Watchdog        = newBool("AGENTGO_WATCHDOG", true, GroupDebug, "patrol running sessions: a run that shows no sign of life for 6 minutes (45 while a tool is running) is stopped and the session gets one turn to continue; a session that stalls 3 times within an hour is stopped and reported instead; set 0 to disable")
	ArmorBreakExtra = newStr("AGENTGO_ARMOR_BREAK_EXTRA", "", GroupDebug, "optional extra system suffix appended only in 破甲 mode (local testing)")
	TestLLMBase     = newStr("AGENTGO_TEST_BASE", "", GroupDebug, "cmd/llmtest: API base to check instead of the saved configuration")
	TestLLMKey      = newStr("AGENTGO_TEST_KEY", "", GroupDebug, "cmd/llmtest: API key for AGENTGO_TEST_BASE")
	TestLLMModel    = newStr("AGENTGO_TEST_MODEL", "", GroupDebug, "cmd/llmtest: model name for AGENTGO_TEST_BASE")
)
