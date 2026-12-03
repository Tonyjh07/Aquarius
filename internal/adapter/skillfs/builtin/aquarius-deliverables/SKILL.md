---
name: aquarius-deliverables
description: Hand over results meant to be kept - when to write a file instead of a message, where to put it, table/code/list shapes that survive copying, and how to report the delivery. Use for reports, documents, scripts or file sets.
---

# Delivering results

## First decide: message or file

A chat message is for reading now. A file is for keeping, forwarding, editing,
or opening in another program.

Write a file when the result will be:

- longer than roughly one screen of text;
- copied into another tool (a spreadsheet, an editor, a mail client);
- revised later, by the user or by you in a follow-up turn;
- part of a set of several files that belong together.

Answer in the message when the result is a short explanation, a decision, or a
reply the user will read once and act on.

When in doubt, deliver both: the file, plus three or four lines in the message
saying what it contains and what to look at first.

## Where to write it

Paths are absolute in this app - there is no working directory. Ask
`host_help` with `{"topic": "storage"}` when you need the data directory
layout, and get the user's target directory from them if the deliverable is
going somewhere specific rather than the app's own data directory.

Do not invent a project folder. If the user gave no destination, put the file
under the app's export directory and say the full path in your reply.

## Shapes that survive a copy

- Tables: keep to six columns or fewer and short cell text. A wider table
  becomes a horizontal scroll in most readers; if the data really is wide,
  write CSV and describe the columns in the message.
- Code: always tag the fence with the language. Untagged blocks lose
  highlighting and readers cannot tell shell from output.
- Long lists: past about twenty entries, write a file and show the first few
  rows in the message with a note that the rest is in the file.
- Numbers: state the unit and the rounding once, near the table, rather than
  repeating it in every cell.

## Reporting the delivery

Name every file you produced, by absolute path, and one line on what it holds.
If a file is a revision of an earlier one, say which and what changed.

Do not treat a saved file as the answer. The user still needs to know what is
in it, or why it is shaped that way.

## Formats

Before promising that an export keeps everything, check what each exchange
format drops: `host_help` with `{"topic": "export"}`. For work the user will
bring back into this app, prefer the app's own format; for work that leaves for
another tool, prefer the target's native one and say what was lost.

## Never

- A file with no path in the reply. "Saved!" without a location is not a
  delivery.
- A giant code block pasted into the chat when the user asked for a script
  they will run again.
- Renaming or restructuring the user's existing files without asking.
