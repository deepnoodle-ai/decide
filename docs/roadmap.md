# Roadmap

Planned work, grouped by area. Each item is one pull request. Check items
off, or remove them, as they land.

## Templates

- [x] **Templates.** Rename "skills" to "templates" (#30).
- [x] **`prompt-injection` and `task-readiness`.** Two built-in templates,
      with a demo repository and issues that have planted problems.
- [x] **`pr-description`.** Check pull request titles and descriptions
      against a team's guidelines, with demo pull requests.
- [ ] **Universal check pack.** One `security` template that asks a
      question per vulnerability class in one request, each named by its
      CWE and OWASP category: SQL injection, command injection, SSRF, XSS,
      weak crypto and more, each measured on labeled cases and planted in
      the demo. The first eight questions ship as `security`; path
      traversal and the rest come next. See
      [check-packs.md](design/check-packs.md).
- [ ] **Go pack, then TypeScript.** Mistakes linters can't see, such as a
      context that never reaches the call that blocks.
- [ ] **Call-path items.** One item per path from an entry point to a
      sink, with the source of every function on it. In the spike, adding
      called code raised every OWASP Benchmark score that needed it.
      Proposed in [call-path-items.md](design/call-path-items.md).
- [ ] **More code templates.** `breaking-change` and `commit-messages`,
      each with planted problems in the demo.
- [ ] **`decide eval`.** Measure a template on labeled examples: agreement
      per question, confident mistakes, suggested thresholds, and
      `--fail-under` for CI. Grading and `command-risk`'s examples first,
      then suggested thresholds, then each other built-in's examples in
      its own pull request. Design: [docs/design/eval.md](design/eval.md).
- [ ] **Built-in names.** A way to run a built-in template that no project
      or user template can replace. The Claude Code plugin works around it
      by running decide from its own folder.
- [x] **Templates in Go.** The `templates` package exports the built-in
      templates' questions and flags (#63).
- [ ] **Model pinning.** An optional `model` in `template.json`, and a
      warning when a resumed run is answered by a different model.

## Running and results

- [x] **Diff input.** `git diff | decide run …` judges each hunk, changed
      file, or added line, and skips lockfiles and generated files.
- [x] **Changed functions.** `--each function` on a diff judges the whole
      function around each change.
- [x] **`--fail-on`.** `decide run … --fail-on flagged|matched` exits 2 when
      any item is flagged or matched, so CI and hooks can block on it. Exit
      1 keeps meaning an error, as with `terraform plan -detailed-exitcode`.
- [ ] **Token usage and cost.** Show input tokens and an estimated cost in
      the run summary, in `--json` output, and in saved runs. Prices come
      from a table of the supported providers' models, dated and linked to
      each provider's pricing page. It can go stale, so label it an
      estimate.
- [x] **Output formats.** `--format json|csv|md|github` on `run`, `runs
      view`, and `runs resume`, keeping `--json` as a shorthand. Markdown is
      for pull request comments and job summaries; `github` writes
      annotations.
- [x] **Answer cache.** On by default: a run asks only about what
      changed. See the [PRD](prds/answer-cache.md).
- [x] **`runs view --top N`.** Flagged items first, then those nearest a
      flag, so a long run reads as a list of where to look.

## Providers and credentials

- [x] **OpenAI's Decisions API.** `--provider openai` and `backend.OpenAI`
      run `gpt-6-luna` through `POST /v1/decisions`, in beta.
- [x] **Gemini's Decisions API.** `--provider gemini` and `backend.Gemini`
      run `gemini-decision-1` through `POST /v1beta/decisions`, in beta.
- [x] **Media on Gemini.** Send images, audio, video, and PDFs to the
      Gemini Decisions API. `audio`, `video`, and `pdf` template inputs,
      and `invoice-check`.
- [x] **One media API.** `decide.WithMedia` attaches files the same way on
      every provider; see the [PRD](prds/media-api.md).
- [x] **Media by URL in Go.** `decide.Media.URL` sends a Files API URI or an
      HTTPS URL to Gemini, and an image URL to OpenAI. The CLI part is
      #104.
- [ ] **Images on TypeSafe Jev.** Send PNG and JPEG images to Jev, a
      preview behind the `TypeSafe-Danger-Zone-Images` header. First, a
      spike measures how the place of the image references in the state
      changes the answers (#106).
- [x] **Media with any template.** A text template also takes an image,
      audio, video, or PDF file that you name, on a provider that reads
      it. See the [PRD](prds/any-input.md) and
      [#111](https://github.com/deepnoodle-ai/decide/issues/111).
- [ ] **Measure text templates on screenshots.** A spike compares
      `code-risk` on screenshots of diffs with the same diffs as text,
      before the docs use it as an example
      ([#112](https://github.com/deepnoodle-ai/decide/issues/112)).
- [ ] **More ways to give the CLI media.** Media templates read only files
      and folders on disk. Not yet: a URL as an argument, a path or URL in
      a record's field, media on stdin, and GIF and HEIC images. See
      [#104](https://github.com/deepnoodle-ai/decide/issues/104).
- [ ] **Delete or prune saved runs.** A media run keeps a copy of each
      file it reads, and nothing deletes runs. See
      [#103](https://github.com/deepnoodle-ai/decide/issues/103).
- [ ] **A media demo.** A fixture in `demo/` and a tape in `site/tapes`
      for `receipt-quality` and `invoice-check`.
- [x] **Images on OpenAI.** Send image templates to the Decisions API as
      base64 data URLs.
- [x] **`decide models`.** List models and check that the provider accepts the credentials.
      Cloudflare, OpenAI, and Gemini can't list models, so they check credentials
      through a read endpoint and show the names decide knows.
- [ ] **Gateways.** Test Vercel AI Gateway and OpenRouter through
      `TYPESAFE_BASE_URL`, then document them.
- [ ] **Saved credentials.** `decide auth login`, so keys need not be
      exported in every shell. Keys go in a file under `DECIDE_HOME` that
      only the user can read. Environment variables still take precedence.

## Extraction

Read values from the state, each with a probability and a checked
position. See the [PRD](prds/extraction.md) and the
[spec](design/extraction.md).

- [ ] **Spike: spans on real responses.** Record Liquid and Clairic
      answers on non-ASCII and object states, and check the source rule.
      It did not run in the first PR, so positions are checked only
      against fakes. The CLI sends files as string states and takes the
      nearest occurrence when offsets miss; the spike says whether
      records need more.
- [x] **Root types.** `Text`, `Number`, `Date`, and `Spans` questions,
      and positions checked against the state.
- [x] **Liquid.** `backend.Liquid` and `--provider liquid`, with `d1.2`.
- [x] **Clairic on Cloudflare.** `clairic` and `clairic-flash`.
- [x] **Extraction templates.** The new types in `template.json`,
      `missing` and `unchecked` flags, and `invoice-fields`.
- [ ] **A recording of `invoice-fields`.** `site/tapes/invoice-fields.tape`
      is written; record it with `LIQUID_API_KEY` set, then show it in the
      recipe.
- [ ] **PDFs on Clairic.** Clairic takes up to four PDFs; the Cloudflare
      transport sends images only. The PRD moved this use case here.
- [ ] **Later, when a user needs them.** `Estimate` (a number with a
      range), `Box` on Liquid and Jev (after #106), and a Perplexity
      backend for `locate`.

## Agents

- [x] **Claude Code plugin.** Installed with `/plugin marketplace add
      deepnoodle-ai/decide`: a command check, a content check, a
      judge tool, and a skill that teaches agents to write
      templates and run decide. Other agents can use its `SKILL.md`
      directly.
- [x] **`/decide:hunt`.** From one fix, find the other places the same bug
      lives. See [fix-one-find-all.md](design/fix-one-find-all.md).
- [x] **`/decide:audit`.** decide ranks every function with `security`;
      Claude reads the top 15 and reports which are real.
- [ ] **`where` in templates.** A prefilter on calls, imports, and text,
      so a check pack or a hunt asks only about likely functions.
- [ ] **MCP server.** `decide mcp`, with tools to run a template or ask a
      question.

## Installing and releases

- [x] **Releases.** `decide --version`, release binaries and checksums for
      each `v*` tag, and a formula in `deepnoodle-ai/homebrew-tap`.

## CI

- [ ] **GitHub Action.** `uses: deepnoodle-ai/decide-action@v1`, in its own
      repository with its own `v1` tag, listed on the GitHub Marketplace.
      It installs a pinned release, diffs the pull request against its
      base, and runs a template with `--format github`, with inputs for the
      template, `--each`, `--fail-on`, and an optional pull request
      comment. Build it after `v0.1.0` is tagged and the recipes have run
      on a real repository, and keep it a thin wrapper over the CLI.

## Docs

- [x] **Documentation site.** `decide.deepnoodle.ai`: a quickstart,
      tutorials that each do one job, and reference, with recordings of
      real runs made from VHS tapes. See the
      [PRD](prds/docs-site.md) and [design](design/docs-site.md). Launched
      with v0.4.0 (#68, #70, #72).
- [x] **Security tutorial.** Find security bugs with Claude Code (#75).
- [x] **Go tutorial.** Make a decision policy from Go (#76).
- [x] **Template tutorial.** Write and test a project template (#77).
- [x] **Launch follow-ups.** Analytics, agent docs, and landing recordings (#74).
- [ ] **Newcomer check.** Time two or three first-time users through the
      quickstart, excluding provider signup (#78).
- [x] **Demo.** A short README recording made with VHS: the landing
      tape's GIF.
- [x] **Recipes.** GitHub Actions reviews, comments, and gates, issue
      labels, GitLab, pre-commit hooks, and CSV exports.
- [x] **Agent recipes.** The Claude Code plugin, and checking a command
      before any agent runs it.
- [ ] **Badges.** CI, Go Reference, and license, once the repository is
      public.

## Repository

- [ ] Allow squash merges only.
- [ ] Protect `main`. The Claude Code plugin installs from it.
- [x] Make the repository public.
- [ ] Turn on private vulnerability reporting, secret scanning with push
      protection, and Dependabot alerts.
- [x] Add the `TAP_GITHUB_TOKEN` secret.
- [x] Tag `v0.1.0`.

## Not planned

- A full-screen terminal interface. The CLI stays small.
- Packing several items into one request. It saves tokens but mixes
  unrelated text into each judgment.
- Running shell commands chosen from an answer. Actions belong in the
  caller's code.
- Falling back to a text model inside the CLI. Thresholds and fallbacks
  belong in `patterns/gate` and `patterns/funnel`.
- An install script, for now. Homebrew and `go install` come first.
- A hosted GitHub App, for now. The action gives the same results without
  a service that holds keys and reads other people's code. Reconsider
  once the action is in wide use.
