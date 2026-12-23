# Copyright (c) 2026 José M. Requena Plens
# SPDX-License-Identifier: MIT

# Model evaluation: how well real language models use arcane-mcp's tools.
# See test/modeleval/README.md and the site page testing/model-evaluation.
#
# Free targets: modeleval-up/down/status, modeleval-fake, modeleval-fake-variants,
# gen-/check-model-corpus, gen-/check-model-results, model-results-dry-run.
# Paid targets (they call a real provider and refuse without MODELEVAL_SPEND=yes):
# modeleval with a real MODELEVAL_MODELS, modeleval-probe.

.PHONY: modeleval-up modeleval-down modeleval-status modeleval modeleval-fake modeleval-fake-variants \
        modeleval-probe gen-model-corpus check-model-corpus gen-model-results model-results-record \
        model-results-replace model-results-dry-run check-model-results

# Shards of the last run; the fake variants write to a directory of their own
# so that a dry run of them never mixes with a real run's shards.
MODELEVAL_SHARDS ?= dist/modeleval/run
MODELEVAL_TIMEOUT ?= 180m
MODELEVAL_FAKE_VARIANTS := fake:wrong-args,fake:no-confirm,fake:declines,fake:overreach

## modeleval-up: start the evaluation's own disposable Arcane (me-docker + me-arcane, 127.0.0.1:16000).
modeleval-up:
	./test/modeleval/scripts/target.sh up

## modeleval-down: remove it, volumes included; safe to repeat.
modeleval-down:
	./test/modeleval/scripts/target.sh down

modeleval-status:
	./test/modeleval/scripts/target.sh status

## modeleval: put the corpus to MODELEVAL_MODELS on MODELEVAL_SURFACES (default dynamic,meta; add individual on request); shards in dist/modeleval/run.
modeleval:
	$(if $(MODELEVAL_MODELS),,$(error MODELEVAL_MODELS is unset: e.g. make $@ MODELEVAL_MODELS=fake:perfect, or anthropic:<model> with MODELEVAL_SPEND=yes))
	MODELEVAL_MODELS='$(MODELEVAL_MODELS)' go test -tags e2e -run TestModelEval -count=1 -v -timeout $(MODELEVAL_TIMEOUT) ./test/modeleval/

## modeleval-fake: the free rehearsal: fake:perfect replays the corpus key and must score 100% on every surface it runs (dynamic,meta unless MODELEVAL_SURFACES says otherwise).
modeleval-fake:
	MODELEVAL_MODELS=fake:perfect go test -tags e2e -run TestModelEval -count=1 -v -timeout $(MODELEVAL_TIMEOUT) ./test/modeleval/

## modeleval-fake-variants: the fake's wrong variants, which must lose points where expected (dist/modeleval/fake-variants).
modeleval-fake-variants:
	MODELEVAL_MODELS=$(MODELEVAL_FAKE_VARIANTS) MODELEVAL_DIR=dist/modeleval/fake-variants \
	go test -tags e2e -run TestModelEval -count=1 -v -timeout $(MODELEVAL_TIMEOUT) ./test/modeleval/

## modeleval-probe: one request per configured model to check the provider accepts what the harness builds (PAID; MODELEVAL_PROBE=full adds a second turn).
modeleval-probe:
	$(if $(MODELEVAL_MODELS),,$(error MODELEVAL_MODELS is unset))
	MODELEVAL_PROBE=$${MODELEVAL_PROBE:-yes} go test -tags e2e -run TestProviderContract -count=1 -v ./test/modeleval/

## gen-model-corpus: regenerate the corpus ledger (test/modeleval/corpus.md) and the corpus block of the pages.
gen-model-corpus:
	go run ./cmd/gen_model_corpus

## check-model-corpus: fail when the ledger or the corpus block is stale, or the corpus names an action the catalog lacks.
check-model-corpus:
	go run ./cmd/gen_model_corpus -check

## gen-model-results: redraw the results block of the pages from the committed record. Measures nothing.
gen-model-results:
	go run ./cmd/gen_model_results -render

## model-results-record: fold a run's shards into test/modeleval/results.json and redraw the pages. Refused rows (fake provider included) are reported and dropped.
model-results-record:
	go run ./cmd/gen_model_results -shards $(MODELEVAL_SHARDS) -render

## model-results-replace: the same, replacing rows the record already publishes under the same key.
model-results-replace:
	go run ./cmd/gen_model_results -shards $(MODELEVAL_SHARDS) -replace -render

## model-results-dry-run: rehearse the whole publishing path into dist/modeleval/dry-run, admitting fake-provider rows and a dirty tree, touching nothing committed.
model-results-dry-run:
	go run ./cmd/gen_model_results -shards $(MODELEVAL_SHARDS) -dry-run

## check-model-results: the offline gate over the record and the pages drawn from it; no record passes with a note.
check-model-results:
	go run ./cmd/gen_model_results -check
