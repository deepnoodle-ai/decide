// Package cloudflare connects decide to the Clef, Clef-flash, Clairic, and
// Clairic-flash models on Cloudflare Workers AI.
//
// NewTransport supplies a decide.Transport. Use it with decide.WithTransport
// and decide.WithModel with "clef", "clef-flash", "clairic", or
// "clairic-flash". The transport handles the Workers AI routes and envelope.
// The decide.Client owns retries and answer validation. Models.List is
// unsupported.
//
// Clef answers noul, choice, and score questions. Clairic reads values: it
// answers text, number, date, and spans questions, and no judgment
// questions. A request with a question type its model does not answer
// fails before any network call with an error wrapping
// errors.ErrUnsupported that names the type and the model. decide never
// splits a request across models.
//
// Clairic takes a map of fields instead of questions, and the transport
// translates both ways. A text question is a text field, number a number
// field with its unit, date a date field, and spans a list of text with
// max as max_items. A number answer's unit is Clairic's, and Clairic gives
// none, so the question's unit is not copied into the answer. A question member Clairic has no option for wraps
// errors.ErrUnsupported. Clairic's instructions are strings, so other
// instructions are sent as their JSON text. Clairic reads only a string
// state, and its field names start with an ASCII letter or '_' and have at
// most 64 characters.
//
// Clairic's answers come back in the System One wire shape. found is
// 1 - p_null. A text answer's text is the quoted text, with its span in
// Unicode code points, end excluded. Number and date answers have no span
// and no text as written. A value whose found is under 0.5 is missing: its
// value and span are null, and Clairic's span and guess are kept as
// clairic_span and clairic_guess. A list becomes passages with their spans,
// and their found when Clairic gives p_nulls. Clairic's other members, such
// as p_null, confidence, and guess, stay in the answer. Response.Raw keeps
// Clairic's answers as it sent them.
//
// Clairic answers each text field in its own pass; other fields share
// passes. Every pass includes the full state and all images, so Clairic
// bills their tokens once per pass. Passes reads the count from
// usage.passes. Clairic and Clairic-flash are in preview, and their shapes
// may change.
//
// The transport is a decide.MediaTransport. It sends PNG, JPEG, and WebP
// images attached with decide.WithMedia, as bytes, before the state, as
// both models place them. It rejects media by URL, audio, video, PDFs, and
// other image formats with errors.ErrUnsupported before any network call.
// Cloudflare documents server-side truncation of long text state to the
// context limit. This package does not shorten state itself.
//
// Requests are checked against the models' limits before they are sent:
// for Clef, at most 64 questions with IDs of up to 100 ASCII letters,
// digits, '_', '.', or '-', 2 to 255 options per choice, and 2 to 10 levels
// per score. Images are limited to four per request, 4 MiB and 16
// megapixels each, 8 MiB of decoded data combined, and 13 MiB for the
// whole request. A photo from a phone camera is often larger: resize it
// before attaching it. A broken image limit wraps errors.ErrUnsupported and
// names the limit and the file's value.
//
// Config reads no environment variables. Use a Workers AI API token and
// account ID. Credentials are redacted from formatting and response bodies.
// Malformed and non-JSON response bodies are suppressed, since they cannot
// be safely inspected for escaped credentials.
// Like decide.Request, a request must not be mutated while a call uses it.
//
// Schemas: https://developers.cloudflare.com/workers-ai/models/clef/ and
// https://developers.cloudflare.com/workers-ai/models/clairic/
package cloudflare
