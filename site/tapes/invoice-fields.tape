# Invoice values: read the number, seller, total, currency, and due date
# from each demo invoice, each with its line in the file.
Set Height 900
Type "decide run invoice-fields $REPO/demo/invoices" Enter
Wait
Sleep 5s
# Expect: ! 1 flagged
