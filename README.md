# GoExamGen

GoExamGen is a small Go web app that reads an uploaded PDF, asks a local LLM to generate exam questions, and returns the generated questions as a PDF.

## Setup

Create a `.env` file from the `.env.template` file.


Configure these settings:

- `MODEL`: model name passed to the selected LLM provider, for example an Ollama model such as `llama3.1`, or the model id the llama.cpp server reports.
- `LLM_BASE_URL`: base URL for the LLM server. For Ollama this is usually `http://localhost:11434`. For `llamacpp`, use the server origin, for example `http://localhost:8080`; a trailing `/v1` is accepted and stripped.
- `LLM_API_PATH`: chat completion route for the `llamacpp` OpenAI-compatible client. Defaults to `/v1/chat/completions`; for Open WebUI, use `/api/chat/completions` and set `LLM_BASE_URL` to the server origin without `/api`.
- `PROVIDER`: LLM provider to use. Supported values are `ollama` and `llamacpp`.
- `LLM_API_KEY`: optional bearer token sent with `llamacpp` requests, for example when the server requires an API key.
- `PORT`: optional HTTP port for the web app. Defaults to `8081` when unset.

Install dependencies and run the app:

```powershell
go mod download
go run .
```

Then open `http://localhost:8081`.

## Docker Specifics

To run with Docker Compose:

```powershell
docker compose up --build
```

`docker-compose.yml` reads the settings through `env_file`, so it uses the same `.env` file as `go run .`.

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
- `github.com/XiaoConstantine/dspy-go`: LLM integration and question-generation pipeline support.
- `github.com/joho/godotenv`: loads local `.env` settings at startup.
- `github.com/ledongthuc/pdf`: extracts text from uploaded PDF files.
