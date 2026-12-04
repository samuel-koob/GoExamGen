# GoExamGen

GoExamGen is a small Go web app that reads an uploaded PDF, asks a local LLM to generate exam questions, and returns the generated questions as a PDF.

## How questions are generated

1. **Ingestion:** every page's text layer is read. Pages with fewer than 30 letters (scans, slides whose text is drawn as outlines, title slides) are rendered with `pdftoppm` and transcribed, by default by sending the page image to the vision model. Transcriptions are cached per PDF in the user cache directory (`~/.cache/goexamgen` on Linux), so re-uploading a deck is cheap.
2. **Outline:** title-only slides (for example "Hypoglycemia") split the deck into sections. The quiz title comes from those section headers or the title slide, never from the model.
3. **Allocation:** questions are spread over the sections in proportion to their pages, with at least one per section and at most two per page. Question types, the position of the correct multiple-choice option and true/false answers are balanced in code.
4. **Generation:** each question is generated from its page alone, with only facts from that page, as JSON with the cited page and supporting evidence. Malformed output is retried.
5. **Verification:** a separate LLM call checks every question against its page (answer supported, distractors false, no outside knowledge, not ambiguous). Failing questions are regenerated up to two times and then dropped.

The answer section of the output PDF names each question's source page. Every run logs a quality report (coverage, answer positions, true/false balance, dropped and regenerated questions).

## Setup

Create a `.env` file from the `.env.template` file.


Configure these settings:

- `MODEL`: model name passed to the selected LLM provider, for example an Ollama model such as `llama3.1`, or the model id the llama.cpp server reports.
- `LLM_BASE_URL`: base URL for the LLM server. For Ollama this is usually `http://localhost:11434`. For `llamacpp`, use the server origin, for example `http://localhost:8080`; a trailing `/v1` is accepted and stripped.
- `LLM_API_PATH`: chat completion route for the `llamacpp` OpenAI-compatible client. Defaults to `/v1/chat/completions`; for Open WebUI, use `/api/chat/completions` and set `LLM_BASE_URL` to the server origin without `/api`.
- `PROVIDER`: LLM provider to use. Supported values are `ollama` and `llamacpp`.
- `LLM_API_KEY`: optional bearer token sent with `llamacpp` requests, for example when the server requires an API key.
- `PORT`: optional HTTP port for the web app. Defaults to `8081` when unset.
- `PAGE_FALLBACK`: how pages without a text layer are read. `vision` (default) sends the rendered page to `VISION_MODEL` through the OpenAI-compatible chat endpoint (`LLM_BASE_URL` + `LLM_API_PATH`, also for Ollama); `ocr` runs Tesseract; `off` skips such pages.
- `VISION_MODEL`: optional vision-capable model for `PAGE_FALLBACK=vision`. Defaults to `MODEL`.
- `MAX_PARALLEL_GENERATIONS`: how many uploads are processed at once. Defaults to `2`; further uploads wait. The LLM server must also serve requests in parallel to gain speed (llama.cpp `--parallel N`, Ollama `OLLAMA_NUM_PARALLEL`).
- `GENERATION_TIMEOUT`: how long one upload may run once it has a slot, in seconds. Defaults to `600` (10 minutes). When it passes, the LLM requests are cancelled, the slot is freed and the user sees an error.

Outside Docker, the page fallback needs `pdftoppm` from poppler on the `PATH` (and `tesseract` for `ocr`). Without it, pages without a text layer are skipped and a warning is logged at startup.

Install dependencies and run the app from the repository root (where `.env` lives):

```powershell
go mod download
go run ./src
```

Then open `http://localhost:8081`.

### Evaluating a deck

`-eval` generates a quiz from a PDF without starting the web server, prints the questions with their source pages and the quality report, and exits with code 1 if an acceptance check fails (missing questions, uncovered sections, more than two questions from one page, one multiple-choice position holding more than half of 5+ answers, or 3+ true/false answers that are all the same):

```powershell
go run ./src -eval src/testdata/endocrine-emergency.pdf -count 10
```

## Docker Specifics

To run with Docker Compose:

```powershell
docker compose up --build
```

`docker-compose.yml` reads the settings through `env_file`, so it uses the same `.env` file as `go run ./src`.

When the LLM server runs on the host machine, set `LLM_BASE_URL` to a Docker-reachable host URL, for example `http://host.docker.internal:11434` for Ollama.

Building the image without Compose:

```powershell
docker buildx build -t goexamgen:latest --force-rm --provenance=false --sbom=false -f Dockerfile .
```

### docker-compose.git.yml

Use this file for deployments straight from the Git repository, for example in Portainer, where no `.env` file exists next to the Compose file:

```powershell
docker compose -f docker-compose.git.yml up --build
```

The differences to `docker-compose.yml`:

- Instead of an `env_file`, each setting is passed explicitly from the environment of whoever runs Compose. Define `MODEL`, `LLM_BASE_URL` and `PROVIDER` in the deployment's environment-variable settings, or export them in your shell before starting Compose. `LLM_API_PATH` defaults to `/v1/chat/completions`; `PORT` defaults to `8081` and `LLM_API_KEY` may stay unset.
- `pull_policy: build` makes Compose build the image from the repository instead of looking for a prebuilt one in a registry.

## Dependencies

Direct Go dependencies:

- `codeberg.org/go-pdf/fpdf`: writes generated questions to PDF output.
- `github.com/XiaoConstantine/dspy-go`: LLM clients for Ollama and OpenAI-compatible servers.
- `github.com/joho/godotenv`: loads local `.env` settings at startup.
- `github.com/ledongthuc/pdf`: extracts text from uploaded PDF files.

Runtime tools (installed in the Docker image): `pdftoppm` (poppler-utils) to render pages and `tesseract` for the OCR fallback.
