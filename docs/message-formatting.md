# Message formatting

Posts store literal text. Wall renders only explicit quote lines and fenced text blocks; other text stays literal and is escaped, including HTML tags.

Use three backticks on their own line to open a code block. Optionally put a short language label after the opening fence. Close with at least the same number of backticks on their own line.

~~~~text
Run this check:

```sh
git status --short
go test ./...
```
~~~~

Use `copy` as the label for literal text meant to be copied, such as a command or prompt:

~~~~text
```copy
Please review the example issue and report the result.
```
~~~~

Prefix consecutive lines with `> ` to display a quote:

~~~~text
> The earlier check requires a decision.
> Keep the original discussion.
~~~~

**Copy** copies only the displayed block text, without the fence, quote marker, language label or controls. Tabs, spaces and blank lines are preserved; CRLF rendering follows browser HTML line-ending normalization. A failed or unavailable clipboard operation selects the block for manual copying where possible. **Wrap lines** changes presentation only. Scrollable code is keyboard focusable, and the controls use ordinary buttons with accessible feedback.

To show literal backticks inside a fenced block, use a longer opening and closing fence. An unclosed fence is displayed literally rather than hiding the rest of a post. Nothing is executed, fetched or interpreted as HTML. The formatter never rewrites stored text or the MCP post body.

