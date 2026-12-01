Each text file is one invoice, such as an invoice email saved as text.
decide asks whether it is an invoice and reads five values from it, in one
request: the invoice number, the seller, the total, the currency, and the
due date. Each value comes with Found, how likely it is to be in the text,
and the line it was read from, which decide checks against the file.

Reading values needs Liquid, which answers yes-or-no questions and reads
values in one request, so set `LIQUID_API_KEY` first. An item that is not
an invoice, or that has no total or no due date, is flagged. Add
`--details` to see a total or date as written, such as `1 234,50 EUR`.

For invoice PDFs, use `invoice-check`. To read values from an image of
an invoice, write a template with only text, number, and date questions
and run it with `--provider cloudflare --model clairic`. decide does not
yet send PDFs to Clairic.
