---
name: aquarius-diagrams
description: Draw diagrams that render here - when a picture beats prose, fence syntax, common parse failures, width limits. Use when asked for a flowchart, sequence/class/ER/state diagram, or when branching steps need a picture.
---

# Drawing diagrams

## When it is worth a picture

Draw one when the reader will re-read the structure: three or more steps with a
branch, several entities with relationships, a message exchange between two or
more parties, or a state machine with transitions.

Do not draw:

- two boxes joined by one arrow - a sentence is shorter and reads faster;
- a linear list of steps with no branch - a numbered list is clearer;
- a picture that only restates the headings of the surrounding text.

A diagram that answers "what connects to what" earns its space. One that only
decorates an answer does not.

## Before writing the fence

Ask the host which diagram types it actually renders and how it handles the
ones it does not. The answer lives in the help tool, not in this skill: call
`host_help` with `{"topic": "render"}`. Do not assume a type is drawn because
the Mermaid syntax accepts it - valid Mermaid that this build does not render
stays a code block.

If the type you wanted is not drawn, say what the diagram would have shown, in
prose. Do not rewrite it into a different type just to get a picture.

## Writing it so it parses

- Tag the fence `mermaid`. A fence tagged with the diagram keyword is plain
  code and will never be drawn.
- Quote node labels that contain spaces plus punctuation, parentheses, quotes,
  colons or slashes: `A["Retry (max 3)"]` instead of `A[Retry (max 3)]`.
- Do not use `end` as a node id or label without quoting it.
- Every decision node needs at least one labelled outgoing edge, otherwise the
  reader cannot tell which branch is which.
- Keep one direction per diagram. Mixing `TD` and `LR` inside one graph makes
  the layout unpredictable.
- Prefer short labels (two or three words). A label that needs a sentence
  belongs in a note below the diagram.

## Keeping it inside the bubble

The host scales wide diagrams down and then crops them, so a very wide graph
loses its right edge. Keep the graph narrow enough to read: roughly eight to ten
nodes across, and split anything larger into two diagrams that each answer one
question.

## When it fails

The host validates the block after the answer is written. If it cannot be
parsed, you get a follow-up message naming the block, the diagram keyword, and
the parser's line and reason. Fix that block in place - do not repost the whole
answer, and do not switch to a different diagram type to dodge the error.

If the same block fails twice, the host stops asking. Say in words what the
diagram was meant to show and move on.

## Never

- ASCII art diagrams made of box-drawing characters: they break on narrow
  windows and cannot be copied into a drawing tool.
- A diagram whose nodes are paragraph-long text.
- Mermaid inside a fence tagged `mmd` in one place and `mermaid` in another
  within the same answer - pick the documented spelling and stay with it.
