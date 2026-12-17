---
title: Providers
description: The five decision models decide runs on, and how to point it at your own service.
---

decide runs on five decision models, through the same commands and
templates:

- **Jev 1.16** by [TypeSafe](https://docs.typesafe.ai/models), the
  default, with the `jev-1.16.0` model (TypeSafe's LTSafe release;
  `jev-latest` and `jev-preview` aliases are also accepted). It reads text only:

  ```sh
  export TYPESAFE_API_KEY=...
  ```

- **d1.2** by [Liquid AI](https://docs.liquid.ai/lfm/models/d1), with the
  `d1.2` model, or `d1.2-ultra`. Liquid's API is the Jev API at another
  address, so it answers the same questions. decide sends it text only.
  Create a key in [Liquid Console](https://console.liquid.ai/dashboard/api-keys).
  Set `LIQUID_BASE_URL` to send requests somewhere other than
  `https://api.liquid.ai/decisions`.

  ```sh
  export LIQUID_API_KEY=...
  export DECIDE_PROVIDER=liquid
  ```

- **Clef** by [Cloudflare Workers AI](https://developers.cloudflare.com/workers-ai/models/clef/),
  with the `clef` model, or `clef-flash` for lower latency. It takes
  images of up to 4 MiB and 16 megapixels each.

  ```sh
  export CLOUDFLARE_AUTH_TOKEN=...
  export CLOUDFLARE_ACCOUNT_ID=...
  export DECIDE_PROVIDER=cloudflare
  ```

  Set `CLOUDFLARE_BASE_URL` to send requests somewhere other than Workers AI.

  With the same credentials, `--model clairic` (or `clairic-flash`, in
  early preview) runs [Clairic](https://developers.cloudflare.com/workers-ai/models/clairic/),
  which reads values and answers no judgment questions. It bills the
  item once per pass, and answers each `text` question in its own pass;
  `--details` shows the passes. It gives positions for text and passages
  in files, not for numbers, dates, or records.

- **GPT-6 Luna** by [OpenAI](https://developers.openai.com/api/docs/guides/decisions),
  with the `gpt-6-luna` model, through the Decisions API, which is in beta.
  It takes images of up to 50 MiB each. Set `OPENAI_BASE_URL` to send
  requests somewhere other than `https://api.openai.com/v1`.

  ```sh
  export OPENAI_API_KEY=...
  export DECIDE_PROVIDER=openai
  ```

- **Gemini Decision** by [Google](https://aistudio.google.com/docs/decisions-api),
  with the `gemini-decision-2` model, through the Gemini Decisions API,
  which is in beta. It is the only provider for audio, video, and PDF
  templates, and it runs image templates too. It takes files of up to
  about 70 MiB, or about 35 MiB for a PDF. Set `GEMINI_BASE_URL` to send
  requests somewhere other than
  `https://generativelanguage.googleapis.com/v1beta`.

  ```sh
  export GEMINI_API_KEY=...
  export DECIDE_PROVIDER=gemini
  ```

- **Mobius Cloud** ([mobiusops.com](https://mobiusops.com)), with the `auto`
  alias, through Mobius Cloud's managed System One endpoint. It routes
  judgments, value extraction, and inline media (up to 4 files and 20 MiB
  total decoded) across configured providers with automatic failover. Set
  `MOBIUS_BASE_URL` (or `MOBIUS_API_URL`) to point somewhere other than
  `https://api.mobiusops.com/decisions`.

  ```sh
  export MOBIUS_API_KEY=...
  export DECIDE_PROVIDER=mobius
  ```

Any other service that speaks the Jev API works too, such as one you host
yourself. Point decide at it with `TYPESAFE_BASE_URL`, along with
`TYPESAFE_API_KEY` and a model name:

```sh
export TYPESAFE_BASE_URL=https://decisions.example.com
decide run sentiment notes.txt --model my-model
```

Choose for one run with `--provider` and `--model`, or for every run with
`DECIDE_PROVIDER` and `DECIDE_MODEL`. Check your setup with
[`decide models`](/reference/cli/#decide-models).

## Files each provider reads

Every provider reads text. Only some read images, audio, video, and PDFs:

| Provider | Images | Audio | Video | PDFs |
| --- | --- | --- | --- | --- |
| Jev | no | no | no | no |
| d1.2 | no | no | no | no |
| Clef | yes | no | no | no |
| GPT-6 Luna | yes | no | no | no |
| Gemini Decision | yes | yes | yes | yes |
| Mobius Cloud | yes | yes | yes | yes |

decide reads PNG, JPEG, and WebP images; MP3, WAV, M4A, AAC, FLAC, OGG,
Opus, AIFF, and WebM audio; MP4, MOV, WebM, MPEG, AVI, WMV, FLV, and 3GP
video; and PDFs. It picks files by their extension and does not read
other files, such as `.gif` and `.heic` images. Convert them first;
renaming a file does not change what it is.

decide uses `--provider`, then `DECIDE_PROVIDER`, then TypeSafe, or, for a
media template, the first provider for its kind with a key set. So an
image template with no provider set runs on the first of Cloudflare,
OpenAI, and Gemini whose credentials are set, and an audio, video, or PDF
template runs on Gemini. The files you name never change the provider.

A text template also takes an image, audio, video, or PDF file that you
name, and a media template takes only media files; see
[Items](/reference/items/#images-audio-video-and-pdfs). A provider that
can't read a file you name stops the run before anything is sent, and the
error names the providers that do.

## Question types each provider answers

Every provider answers judgments: `noul`, `choice`, and `score`. Only
two read [values](/reference/templates/#questions-that-read-values):
`text`, `number`, `date`, and `spans`.

| Provider | Judgments | Values |
| --- | --- | --- |
| Jev | yes | no |
| d1.2 | yes | yes, in the same request |
| Clef | yes | no |
| Clairic | no | yes |
| GPT-6 Luna | yes | no |
| Gemini Decision | yes | no |
| Mobius Cloud | yes | yes, in the same request |

For a template that reads values, decide uses `--provider`, then
`DECIDE_PROVIDER`, then the first of these with a key set that answers
every question in it: Liquid, then Cloudflare with the `clairic` model,
which needs a template of values only. decide never splits a template's
questions across providers. With no such key, or a provider that can't
answer, the run stops before anything is sent and says which key to
set:

```text
Error: invoice-fields reads values, and OpenAI answers only yes-or-no, choice, and score questions
Hint: Run it with --provider liquid, and set LIQUID_API_KEY
```

Liquid reads text only. To read values from images, use a template with
only value questions. Choose `--provider mobius` to route through Mobius
Cloud or `--provider cloudflare --model clairic` to call Clairic directly.
Mobius accepts both `auto` and `clairic` for this task. No provider reads values
from a PDF, audio, or video file in decide yet, or answers judgments and
values about an image in one request; decide says so before it sends
anything.
