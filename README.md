# GoExamGen

GoExamGen is a small Go web app that reads an uploaded PDF, asks a local LLM to generate exam questions, and returns the generated questions as a PDF.

## Setup

Create a `.env` file from the `.env.template` file.


Configure these settings:

- `MODEL`: model name passed to the selected LLM provider, for example an Ollama model such as `llama3.1`, or the model id the llama.cpp server reports.
- `LLM_BASE_URL`: base URL for the LLM server. For Ollama this is usually `http://localhost:11434`. For `llamacpp` this is the server root, for example `http://localhost:8080`; a trailing `/v1` is accepted and stripped, because the app calls the OpenAI-compatible `/v1/chat/completions` endpoint so the model's chat template is applied.
- `PROVIDER`: LLM provider to use. Supported values are `ollama` and `llamacpp`.
- `LLM_API_KEY`: optional bearer token, only needed when the `llamacpp` server was started with `--api-key`.
- `PORT`: optional HTTP port for the web app. Defaults to `8081` when unset.

Install dependencies and run the app:

```powershell
go mod download
go run .
```

Then open `http://localhost:8081`.

# Docker Specifics

To run with Docker Compose:

```powershell
docker compose up --build
```

When the LLM server runs on the host machine, set `LLM_BASE_URL` to a Docker-reachable host URL, for example `http://host.docker.internal:11434` for Ollama.

Building an image is done by `docker buildx build -t goexamgen:latest --force-rm --provenance=false --sbom=false -f Dockerfile .`

## Dependencies

Direct Go dependencies:

- `codeberg.org/go-pdf/fpdf`: writes generated questions to PDF output.
- `github.com/XiaoConstantine/dspy-go`: LLM integration and question-generation pipeline support.
- `github.com/joho/godotenv`: loads local `.env` settings at startup.
- `github.com/ledongthuc/pdf`: extracts text from uploaded PDF files.
