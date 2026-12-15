# Memory benchmarks and training export

Use [pcas-eval](../cmd/pcas-eval/) outside the production service.
Keep input data, batch requests, saved state, scores and training examples private.
Use a new output prefix outside Git for each run. Files use mode `0600`.
No command submits a batch, fine-tunes a model or installs it in PCAS.

## Select questions

Use a JSON array from [LongMemEval](https://github.com/xiaowu0162/LongMemEval) (S or M) or [LoCoMo](https://github.com/snap-research/locomo).
Keep the file unchanged while the command reads individual histories.

```sh
go build -o /tmp/pcas-eval ./cmd/pcas-eval
data=/var/tmp/longmemeval_s.json
/tmp/pcas-eval benchmark --dataset "$data" --validate --sample 100 --seed 42
```

The sampler shuffles each type or category and draws in rotation without replacement.
It redistributes seats when a category runs out. Use `--sample 0` for all questions.
Unzoned timestamps use UTC. LoCoMo uses the last session time for the question.
The judge expects abstention for LoCoMo category 5 and LongMemEval IDs ending in `_abs`.
The LoCoMo adapter uses available image captions. It does not retrieve images.

## Prepare a frozen database

Use a disposable local PostgreSQL instance with pgvector.
Create an empty database owned by a role with `CREATEDB` and extension installation rights.
Use a loopback PostgreSQL URI and a database name that starts with `pcas_eval_`.
The only optional URI parameter is `sslmode`.
Set `PCAS_EVAL_BASE_URL` to an OpenAI-compatible API root including the version path.
Set `PCAS_EVAL_API_KEY` in the environment.

Set `rates` to a JSON object with the current input and output prices in USD per million tokens.
Include every answer model, the judge, reader and embedding model. Zero means free.
The following values illustrate the format. Replace them before measuring cost.

```sh
dsn='postgres://localhost/pcas_eval_history?sslmode=disable'
rates='{"gpt-4o-mini":{"input":1,"output":2},"text-embedding-3-small":{"input":0.1,"output":0},"qwen-2.5-14b":{"input":1,"output":3}}'
/tmp/pcas-eval benchmark --dataset "$data" --sample 100 --seed 42 \
  --template-dsn "$dsn" --prepare-template --prices "$rates"
```

Preparation calls live models. Check your provider budget first.
Each distinct chronological history gets an isolated owner. Each session becomes one dated source with speaker labels.
The worker runs extraction, indexing, organization, comparison and current-state jobs with product rate limits.
The default `--prepare-timeout 48h` bounds waiting for deferred work. Increase it for large histories.
The tool rejects failed or incomplete preparation.
It records history hashes and owner mappings in a database comment and disables connections to the completed template.
Use the same preparation and embedding models for subsequent runs. A prepared set can serve any subset of its histories.
The runner clones the template for workers and removes those copies on exit. The original template remains sealed.

For the optional PostgreSQL test, set `PCAS_BENCH_TEST_DSN` to a local URI with the same naming rules.
The test creates and removes its own random database. It uses an in-memory model transport.

```sh
go test -race ./cmd/pcas-eval -run TestFrozenHistories -count=1
```

## Run the comparison

```sh
/tmp/pcas-eval benchmark --dataset "$data" --sample 100 --seed 42 \
  --template-dsn "$dsn" --prices "$rates" --concurrency 4 \
  --models gpt-4o-mini,qwen-2.5-14b --judge gpt-4o-mini \
  --out /var/tmp/memory-live
```

Use provider-specific model IDs. The defaults are `--reader gpt-4o-mini` and `--embedding text-embedding-3-small`.
For [OpenRouter Decisions](memory-service.md#openrouter-decisions), set `OPENROUTER_API_KEY` and select a decision preset with `--reader typesafe/jev-1.14`.
Only the JEV arm calls the Decisions endpoint. The other calls still use `PCAS_EVAL_BASE_URL` and `PCAS_EVAL_API_KEY`.
Use `--preparation-reader` to match the template text model if it differs from `gpt-4o-mini`.
Include the preparation model in `--prices`. A decision model price overrides its fallback input rate.
The runner prepares each question and arm once for all answer models.
It sets the question time for retrieval and context display.
It submits no desk actions and saves no turns to searchable history.
Use `--arms` with a comma-separated subset to restrict the comparison.

| Arm | Input to the answer model |
|---|---|
| `L1_raw_context` | The top six raw sessions by distinct lexical matches, newest first on ties. Each excerpt has at most 1,200 characters. Change the count with `--top-k`. This arm can run alone without PostgreSQL. |
| `L2_structured_claims` | Direct lexical and entity claim hits without vector ranking, graph expansion, excerpts or current state. |
| `L3_hybrid_vector_graph` | Rank fusion, structured hits, graph neighbors and scoped source excerpts. |
| `L4_current_state` | Secretary context with hybrid retrieval, applicable requirements, handover, deadlines and resident directory. Evidence review is off. |
| `L4_jev_full` | The same context with the registered JEV review, validated pointers and selective evidence expansion. |

The offline reader uses the provider timeout instead of the interactive deadline.
An invalid review or unavailable query vector stops the run. The score field `jev_reviewed` identifies actual reviews.
A question with no expandable evidence can skip review.
One semantic judge scores each response against its reference. These scores use the PCAS judge rubric.

## Run two OpenAI batches

Use [OpenAI Batch](https://developers.openai.com/api/docs/guides/batch/) for the answer and judge calls.
Context preparation still uses online embeddings and JEV where applicable.
The raw arm alone can export without credentials.

```sh
out=/var/tmp/memory-batch
/tmp/pcas-eval benchmark --dataset "$data" --sample 100 --seed 42 \
  --template-dsn "$dsn" --prices "$rates" --out "$out" \
  --batch-export "$out.requests.jsonl"
# Submit each printed file separately. Combine answer responses in one JSONL file.
/tmp/pcas-eval benchmark --out "$out" --batch-import "$out.answers.jsonl" \
  --batch-export "$out.judge.jsonl"
# Submit the judge file and download its responses.
/tmp/pcas-eval benchmark --out "$out" --batch-import "$out.grades.jsonl"
```

Keep the two private `*.state.json` files with the same output prefix.
They contain reference answers and may contain prompts or generated answers. Never upload these files.
Only judge requests contain references. Each answer model gets a separate request file.
Each response must have the expected `custom_id`. Order does not matter.
Missing, duplicate, failed or unknown responses stop aggregation.
Batch pricing uses the reported cost when present. Otherwise the runner halves the configured token rates.

The JSON report contains per-query scores and overall and category metrics.
Markdown and CSV summarize the metrics. The SVG files show the ladder, Pareto frontier and JEV efficiency.
The `_jev_efficiency.svg` chart compares both L4 arms for each model.
It shows mean answer prompt tokens, P95 latency in milliseconds and accuracy.
Live `latency_ms` includes the shared recall and JEV time plus the individual answer call. It excludes the judge.
Each group uses the nearest rank for `p95_latency_ms`. Zero in batch reports means the latency was unavailable.
Each point charges query embeddings, JEV and answer generation, excluding preparation and judging.
The JEV token reduction compares the answer prompts of the two L4 arms.
The score log is `<out>_scores.jsonl`.

## Score the untuned holdout

Use the JSON report from the tuning run. Prepare a template that covers all 500 questions first.
A template prepared for only 100 questions cannot serve the full run.

```sh
/tmp/pcas-eval benchmark --dataset "$data" --sample 0 --template-dsn "$dsn" \
  --prices "$rates" --models gpt-4o-mini,qwen-2.5-14b --judge gpt-4o-mini \
  --holdout-from /var/tmp/memory-live.json --out /var/tmp/memory-full
```

Alternatively, supply `--tune-ids q1,q2` or a file with comma-separated or newline-separated IDs.
The runner reads distinct `scores[].question_id` values across models and arms.
It rejects missing questions, an empty tuning list or an empty holdout.
Supply the selection at batch export or import. Later imports retain the saved selection.
The Markdown report shows **All Questions (500)** and **Untuned Holdout Set (400)** for 100 distinct tuning questions.
JSON keeps the full `question_count` and `metrics` at the top level. The `holdout` object contains both fields for untuned questions.
CSV and charts cover all questions.

## Harvest reviewed examples

Use a private PostgreSQL snapshot or a read-only account. Limit that account to the approved owners.
The command reads every visible owner. Keep credentials out of command history and process arguments.
For example, use a PostgreSQL password file and a DSN without a password.

```sh
/tmp/pcas-eval harvest --database-url "$PCAS_READONLY_DSN" --allow-partial --out /var/tmp/increment
/tmp/pcas-eval harvest --database-url "$PCAS_READONLY_DSN" --traces /var/tmp/reviewed.jsonl \
  --min-samples 500 --out /var/tmp/combined
```

The database reader uses one read-only, repeatable-read transaction and rolls it back.
It reads [call payloads](../internal/postgres/migrations/068_model_call_payloads.sql), settled usage and application outcomes.
It follows versioned dependencies, including reader candidates, desk history, run references and source evidence.
Secretary and deputy answers require an applied result. Tool plans can come from request metadata or the result receipt.
Structured extraction requires a completed source extraction. The reader matches each statement and quotation to a current, compared claim.
Missing or stale dependencies, incomplete adjacent-message evidence, smoke requests and X sources disqualify examples.
The reader checks excluded or stale `training_samples`, context exclusions and optional `training_excluded` flags on turns and sources.
If visible, `record_exclusions(owner_id, record_id)` also applies. The repository migrations do not require this table.
The reader can check only recorded dependencies. Review the export for unrecorded context before training.

JSONL works separately or alongside the database. Both sources share filtering, deduplication and splitting.
The JSONL producer must supply current owner exclusions and complete transitive lineage.
Include dependencies from tools, earlier turns, candidate memories and source evidence, including discarded candidates.
Never infer eligibility from the masked aliases. Regenerate traces after exclusions, corrections or erasure.

Use one [Trace](../cmd/pcas-eval/harvest/filter.go) per JSONL line. This fictional example shows a secretary answer.

```json
{"turn_id":"t1","conversation_id":"c1","session_id":"s1","function":"secretary","stage":"answer","application":"applied","outcome":"returned","cost_usd":0.002,"lineage_complete":true,"training_exclusions":[],"lineage":[{"id":"m1"},{"id":"s1","connector":"capture","role":"user"}],"prompt":{"jev":{"query":"Which city?","candidates":[{"id":"M1","line":"M1 | 2023-06-04 | fact | Rome"},{"id":"S1","line":"S1 | 2023-06-05 | user | Coffee"}],"keep":["M1"],"open":[],"dropped":["S1"],"_reason":"Only the first entry identifies a city.","fallback":""}}}
```

- Map the payload's `prompt_json` to `prompt` and `request_meta.toolTraces` to `toolTraces`.
  Set `smoke_id` for any smoke request. Supply `excluded` and `stale` on affected lineage entries.
  Missing lineage, absent exclusions, X references, failed turns, smoke requests and truncated calls are ineligible.
- For `tool_route`, include `prompt.rawPrompt` and ordered tool calls with round, tool, reason, query and count.
  The target is a route plan. Three consecutive empty calls, failed tools and plans with no hits are ineligible.
- For `memory_extract`, set `function` to `extraction`. Supply the original JSON strings in `prompt.rawPrompt` and `raw_output`.
  Match each item to one entry in `claims` with `subject_type`, `compared` and `retired`.
  Every statement needs a concrete subject type, a source quotation, confidence of at least 0.8 and survival after comparison.
  Calls with separate signals or relations do not qualify. Without a recorded reason, metadata describes the filter checks.
- For public benchmark histories approved for training, add `--record-jev` to the initial benchmark command.
  Pass its `_jev.jsonl` and `_scores.jsonl` together. These offline reviews always require a passing judge score.
  The score filter is optional for recorded secretary calls. It matches `turn_id`.

```sh
/tmp/pcas-eval harvest --traces /var/tmp/calls.jsonl \
  --tracks jev_sieve,tool_route,memory_extract --min-samples 500 --max-samples 1500 \
  --out /var/tmp/gold
# Example for an approved small benchmark sample
/tmp/pcas-eval harvest --traces /var/tmp/memory-live_jev.jsonl \
  --judge-passes /var/tmp/memory-live_scores.jsonl --tracks jev_sieve \
  --min-samples 1 --out /var/tmp/sieve
```

The exporter masks UUIDs, deduplicates normalized input and takes high-quality examples in rotation across tracks.
New JEV samples include the selected reader's input tokens, output tokens, cost and estimation status under `metadata.reader_usage`.
Their `metadata.cost_usd` uses the reader charge, including zero for free calls. Older traces retain the original trace cost.
JEV quality indicates a validated decision. Tool quality measures the fraction of calls with hits.
Extraction quality uses the lowest item confidence. These scores do not indicate owner confirmation.
The default minimum is 500. Use `--allow-partial` or `--min-samples 1` for an incremental snapshot.
The exporter fails below the minimum. It never pads a dataset.
The manifest records `source_mode` as `database_readonly`, `jsonl` or `database_readonly+jsonl`.
Each entry in `tracks` records the training and validation counts separately.
The split targets 10% validation per track and keeps linked conversations and sessions together.
A single conversation produces an empty validation file.
The manifest records the actual counts, label ratios and [Axolotl](https://docs.axolotl.ai/docs/dataset-formats/conversation.html) configurations.
Review the text for other personal information before training. UUID masking does not anonymize free text.

```sh
jq -r '.axolotl_yaml["14B"]' /var/tmp/gold_manifest.json > /var/tmp/gold-14b.yml
axolotl train /var/tmp/gold-14b.yml
```

## Compare a local JEV adapter and roll it out

Serve the tuned adapter through a trusted vLLM or Ollama OpenAI-compatible endpoint.
Use the served model ID for the adapter. Verify that the PCAS process can reach the endpoint.
Merge this example into the existing `PCAS_MODELS_FILE` (`models.json`). Keep the existing primary provider and other settings.

```json
{
  "jevShadowProvider": "local-jev",
  "jevCanaryPercent": 0,
  "providers": [
    {
      "id": "local-jev",
      "name": "Local JEV",
      "protocol": "openai",
      "base_url": "http://127.0.0.1:8000/v1",
      "model": "jev-lora-14b",
      "max_output_tokens": 256,
      "local": true,
      "cost_mode": "free"
    }
  ]
}
```

For Ollama, use the local API root, for example `http://127.0.0.1:11434/v1`, and the installed model name.
Set `key_env` if the endpoint requires a key. Use a dedicated text provider with zero token prices.
The automatic router skips this provider. Do not assign it to another role.
Restart PCAS after each configuration change.

At zero percent, the local shadow and the primary reader receive the same masked digest through the gateway.
Only the primary decides which evidence to use. The secretary cancels unfinished shadow work when the primary returns.
Inspect the answer payload under `prompt_json.jev.shadow` in `/observe`.
The comparison includes provider and model IDs, elapsed milliseconds, keep-set intersection over union and exact open-set agreement.
Two empty sets agree. Exclude comparisons with a fallback label, including `not_ready`, from agreement rates.
The harvest manifest groups `jev_shadow` observations by provider and model before sample selection.
Check `compared`, `mean_keep_overlap_pct`, `open_matches` and `fallbacks` together. Slow shadows can bias the completed comparisons.

After checking agreement and answer quality, increase `jevCanaryPercent` in steps, for example 5, 25 and 100.
The first eight SHA-256 bytes of the turn ID, read as a big-endian integer modulo 100, select the bucket.
Buckets below the percentage use the local reader. Other buckets retain shadow comparison.
A canary gets up to 300 ms. Failure or invalid labels send the review to the primary within the shared 950 ms deadline.
If both fail, the secretary uses its existing evidence fallback.
The call journal separates `reader:jev:shadow`, `reader:jev:canary` and `reader:jev` to preserve recovery and accounting.
For rollback, set the percentage to zero. Remove both JEV settings and the dedicated provider to stop local calls.
