# Crynux AS MCP

## Scope

Crynux AS exposes Model Context Protocol (MCP) access to the project Raw Task API for LLM (`task_type` `1`), Image (`task_type` `0`), and Video (`task_type` `3`), and to the project Cost Level settings.

There are two delivery forms:

* **Remote MCP**: Streamable HTTP hosted by Crynux AS, with a bearer-authenticated URL and an alternative URL containing the project API key.
* **Local MCP package**: an npm stdio package and a Claude Desktop `.mcpb` wrapper that call the same project-authenticated HTTP API from the operator machine.

The local package authenticates to the Raw Task API with `Authorization: Bearer <token>`. Both Remote MCP URLs require an active project and valid project credentials.

## Public Result Download Links

Image and Video Raw Task jobs MUST receive one `result_download_hash` at create time. When a task view reports `status` `success`, AS MUST include ready-to-use public download URLs on that view, built from configured `http.public_origin` ([configuration.md](./configuration.md)):

* Image: `result_download_urls` (absolute URL array, one entry per image index)
* Video: `result_download_url` (absolute MP4 URL)

MCP tools and guides MUST present those fields from get/status responses. Clients MUST NOT assemble public download URLs from the hash.

These public routes MUST NOT require `Authorization`. Unknown hash, non-Image path for an Image hash, non-Video path for a Video hash, job not successful, missing result file, and retention-cleaned jobs MUST return HTTP 404.

LLM jobs MUST NOT receive `result_download_hash` or download URL fields. Authenticated Raw Task result routes under `/api/<endpoint_token>/v1/inference_tasks/...` remain unchanged.

Result files remain under `llm.task_result_dir` and are removed with the job by `llm.job_retention_days` cleanup. After cleanup, public hash downloads MUST return HTTP 404.

## Remote MCP

### Endpoint

Both URLs serve the same Streamable HTTP MCP instance for `POST`, `GET`, and `DELETE`:

| URL | Credential |
|-----|------------|
| `/api/<endpoint_token>/mcp` | `Authorization: Bearer <token>`, with a project API key or a valid owner JWT. |
| `/api/<endpoint_token>/<api_key>/mcp` | Project API key in the URL path. No Authorization header is required. |

Each request is authenticated before MCP dispatch, including requests that reuse an MCP session. The URL credential must match the active project identified by `endpoint_token`. Invalid or rotated keys and keys belonging to a different project return HTTP 401. Raw Task and OpenAI-compatible routes under `/api/<endpoint_token>/v1` retain their header-based authentication.

### Deployment logging

Treat the complete URL containing the API key as a credential. AS redacts it from request paths and Referer values in access logs and suppresses request dumps in panic recovery for credentialed requests.

Before enabling this URL in the WebUI, configure the reverse proxy and tracing pipeline to omit credentialed URLs. Record method, status, and timing in proxy access logs, with a sanitized route if needed. Exclude the raw request line, request URI, and Referer. Ensure proxy errors also redact request lines before persistence, including errors generated before upstream dispatch. Configure trace attributes to use the route template and exclude raw URLs and Referer. Validate every layer with a disposable key on successful, unauthorized, missing-route, and failed requests before rollout.

### Tools

Remote MCP MUST provide:

| Tool | Behavior |
|------|----------|
| `list_models` | List models. Optional catalog filter: chat, image, video, or merged. Video rows carry the Raw Task catalog’s `generation_modes` for that exact row. Rows sharing an ID can support different modes. An empty array means undeclared support. |
| `create_task` | Create one Raw Task (`task_type` `0`, `1`, or `3`). |
| `batch_create_tasks` | Batch create (1–100 items). |
| `estimate_task_credits` | Dry-run create-time Credits and fee for one Raw Task under the current Cost Level. |
| `get_task` | Get one task status view. |
| `batch_get_task_status` | Batch status (1–100 IDs). |
| `abort_task` | Abort one task. |
| `batch_abort_tasks` | Batch abort (1–100 IDs). |
| `get_task_llm` | Return the LLM result JSON text for a successful LLM task. |
| `get_cost_level` | Return the project's Cost Level settings. |
| `set_cost_level` | Partially update the project's Cost Level settings. Tool description MUST require explicit user authorization before calling; without it the client MUST only propose suggested settings. |
| `get_cost_level_hints` | Return Crynux Network Static bounds, median, live queue high/low, and Max Credits default for reasonableness checks. |

Remote MCP MUST NOT provide any Image or Video `download_*` or `save_*` tool, including batch download or save.

When an Image or Video task succeeds, tool responses MUST include `result_download_urls` or `result_download_url`, and guides MUST instruct the client to present those URLs. Guides MUST state that bulk local save requires the local MCP package.

`create_task` and `batch_create_tasks` tool descriptions MUST instruct the client to read resource `crynux://guides/raw-task` before calling. Those descriptions MUST also state that a `model_not_ready` create result still includes `client_task_id` and that the task keeps running so the client MUST continue with `get_task` / batch status.

`get_cost_level`, `set_cost_level`, `get_cost_level_hints`, and `estimate_task_credits` tool descriptions MUST instruct the client to read resource `crynux://guides/cost-level` before calling. The `set_cost_level` tool description and Cost Level guide MUST state that the client MUST NOT call `set_cost_level` unless the user explicitly authorizes changing Cost Level, and that without that authorization the client MUST only propose suggested settings. Cost Level get/set/hints MUST use the same validation and field meanings as the ProjectAuth HTTP routes in [raw-task-api.md](./raw-task-api.md). `get_cost_level_hints` MUST NOT return Provider fields.

`estimate_task_credits` MUST accept `task_args`, `task_type`, and optional `min_vram` with the same meanings as `create_task`. It MUST call `POST /inference_tasks/estimate` semantics: create-time Credits and fee under the current Cost Level, without creating a job or locking Credits. The tool description MUST state that this is a create-time estimate and that LLM settlement MAY differ when actual token usage differs from the precheck estimates.

The project API key and an owner JWT MUST be allowed to read and update Cost Level for that project through MCP and through `GET`/`PUT /api/<endpoint_token>/v1/cost_level` and `GET /api/<endpoint_token>/v1/cost_level/hints`.

### Resources and prompts

Remote MCP and Local MCP MUST expose the same resources and prompts. Guide markdown source of truth MUST live under `api/mcp/guides/` in this repository. After changing those files, operators MUST copy the same files into `crynux-as-webui/mcp/stdio/guides/` so the published local package stays aligned. The local package MUST NOT fetch guide text from the Remote MCP HTTP API at runtime.

Resources are application-controlled. MCP does not guarantee that a client injects resource bodies into the model context before tool calls. Critical workflow rules that must be visible without a resource read MUST also appear in tool descriptions. Longer reference text MUST live in resources.

Remote and Local MCP MUST expose these resources (MIME `text/markdown`):

| URI | Content |
|-----|---------|
| `crynux://guides/raw-task` | Main guide: what MCP can do; workflow and errors (including `model_not_ready` with continuing `client_task_id`); model overview; **explicit split** of what `vram-models` vs each `task-args/*` guide contains; TaskArgs overview pointers; Cost Level pointer |
| `crynux://guides/cost-level` | Cost Level modes, field values, how to use hints for reasonableness, queue/Credits relationship, and create-time Credits estimate |
| `crynux://guides/vram-models` | **Model/quant selection only:** which Chat, Image, and Video model and quant to use on 24/32/80/96 GB GPUs |
| `crynux://guides/task-args/llm` | **LLM TaskArgs only:** field reference (schema link on `main`, defaults, AS create rules) and complete example JSON for each VRAM-tier LLM model listed in `vram-models` |
| `crynux://guides/task-args/image` | **Image TaskArgs only:** field reference and complete example JSON for each VRAM-tier Image model |
| `crynux://guides/task-args/video` | **Video TaskArgs only:** field reference (media modes, `task_config`, quant) and complete example JSON per VRAM tier |

The main guide MUST state what each of `vram-models` and `task-args/*` contains. It MUST NOT embed full TaskArgs detail, full Cost Level detail, or the full VRAM Chat / Image / Video model lists. Those MUST be read from the dedicated resources when needed.

Remote and Local MCP MUST expose these prompts, each with required argument `user_request`:

| Name | Behavior |
|------|----------|
| `run_llm_task` | Instruct the client to run one LLM Raw Task end-to-end and return text via `get_task_llm` |
| `run_image_task` | Instruct the client to run one Image Raw Task end-to-end and present `result_download_urls` |
| `run_video_task` | Instruct the client to run one Video Raw Task end-to-end and present `result_download_url` |

MCP guide and prompt text MUST NOT mention Provider models or Provider routing.

### Batch scope

Remote MCP MUST support batch create, status, and abort for LLM, Image, and Video. Remote MCP MUST support `get_task_llm` per task. Remote MCP MUST NOT provide a batch Image/Video download or save tool.

## Local MCP Package

### Artifacts

* **`mcp/stdio`**: npm package that implements all local MCP tools over Raw Task HTTP. It is published to the npm registry.
* **`mcp/mcpb`**: Claude Desktop `.mcpb` wrapper. It MUST depend on a pinned published version of the stdio package, run `npm install`, then `mcpb pack`. It MUST NOT vendor or copy stdio source by file path.

stdio and mcpb release versions MUST match. A single manual GitHub Action MUST publish them in this order for one `version` input: npm publish stdio, update mcpb dependency and pack, write `public/mcp/crynux-as-mcp-<version>.mcpb`, update WebUI download/config references, then commit and push.

### Tools

Local MCP MUST provide every Remote MCP tool listed above, calling the project-authenticated HTTP API under `/api/<endpoint_token>/v1`.

Local MCP MUST additionally provide:

| Tool | Behavior |
|------|----------|
| `save_task_llm` | Download LLM result JSON/text to a local file; return the path. Supports one task or a batch of task IDs. MUST NOT put the full body into the tool result by default. |
| `save_task_image` | Download Image PNG(s) to a local directory; return paths. Supports one task or a batch. |
| `save_task_video` | Download Video MP4 to a local directory; return the path. Supports one task or a batch. |

Save tools MUST require `output_dir` and MUST write files under that directory. Image and Video save MAY use the authenticated Raw result routes or the public hash URLs.

Local MCP MUST register the same resources and prompts as Remote MCP, reading bundled copies of the guide markdown shipped with the stdio package.

### Configuration

Local package user config MUST include:

* `base_url`: the project Base URL ending with `/api/<endpoint_token>/v1` (the same URL shown in Crynux AS WebUI).
* `api_key`: project API key.

## Division of Use

Zero-install clients (Claude Connectors, Cursor URL headers) MUST use Remote MCP and open or share public Image/Video download links.

Operators who need bulk or automated local files MUST install the local MCP package and use the `save_task_*` tools.
