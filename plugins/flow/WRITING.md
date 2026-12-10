# Writing on GitHub

Everything a flow skill writes on GitHub is read by a person with the diff or the code open: a PR
body, a review reply, a PR or issue comment, an issue. Write for that reader. The repository's PR
contract (Workflow → PR contract) decides which sections a body has. This file decides how long
each one is.

## Rules

1. **Say each thing once, where it belongs.** Never restate the title, the diff, the file list,
   another section, or the review bot's summary.
2. **Behaviour, not files.** "What changed" says what is different for a user, a caller or an
   operator. The paths are in the diff.
3. **Outcomes, not transcripts.** One line per check: the command and its result
   (`rspec spec/x_spec.rb: 139 examples, 0 failures`). Never paste output the reader can rerun, and
   never narrate the order you worked in.
4. **History only when it changed the result.** Give the final validator verdict, not every pass,
   and a deviation, not every draft. A note that was fixed is in the diff. Only a note left
   unfixed needs a line.
5. **One line per list item:** a deviation, a tradeoff, a rebuttal, a "not verified" item. Add a
   second sentence only for the "because".
6. **Omit what has nothing to say** when the contract allows it. A required section with nothing
   to say gets the contract's empty value (`None.`), never filler.
7. **No preamble, recap, thanks, hedging or decorative bold.**

## Budgets

These apply to prose. Tables, screenshots, the contract's checked lines and the lines a skill reads
back are exempt and keep their exact form: `Rigor:`, `Validator:`, `Closes #N`, the effort markers,
operator-action lines, the `### Harness problems` list.

| Text | Budget |
|---|---|
| A PR body's prose | about 2,000 characters. A bigger change earns more, a longer process does not |
| One section | 5 lines |
| A review reply | 1–2 sentences: `Fixed in <sha>. <what changed>.`, or the reason and the `path:line` it rests on |
| A status comment (parked, blocked, close-out) | 10 lines |
| An issue or plan | its content. The rules still apply, the budgets do not |

## Before posting

Reread the text as that reader. Delete every sentence they would not miss, then check each budget.
Over budget means cutting, not more compact wording.
