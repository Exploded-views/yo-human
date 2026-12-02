---
name: reaching-your-human
description: Use when you have the yo-human MCP tools (notify, levels, resolve, status) and need to reach your human, or when one of those calls comes back with a non-zero exit. It covers choosing a level, dedup keys, queued results and refusals. It does not decide whether to notify; your own rules do.
---

# Reaching your human

The yo-human tools are a way to reach the human, not a decision-maker. Your own rules and
operating model decide **whether** the human is needed and **how loud**. If they say nothing is
needed, do not call a tool because it is there.

For the command line version of the same contract, see `skills/yo-human/SKILL.md`.

## Before you send

- Call `levels` first and choose the level whose `use_when` matches your situation. Read it once
  per session. Never guess a level name: the names are the human's and differ per person.
- Never probe or test-send to learn how the tools work. A test message reaches a real person, and
  a loud one wakes them. `page` and `channel test` are CLI-only; you do not have them here.
- Never put a secret in any field: tokens, keys, passwords, connection strings. Name where it is
  (the file or log) and tell the human to rotate it.
- Pass `ask`, one or two sentences saying what the human must do, even when the level says it is
  optional.

## Dedup and resolve

- Give `dedup_key` to anything that may repeat or that you will fix later: a watcher in a loop, a
  failing job, a health check. One stable key names one incident (`disk-full-build-host`), never a
  timestamp or a counter. A repeat at the same or a lower level is suppressed (exit 0), so the
  human is not paged twice.
- In a loop, repeat the same `notify` with the same `dedup_key` on every pass while the problem
  lasts. Do not stop after the first send: the repeats deliver the reminder and retry an incident
  that never reached the human.
- When it is fixed and verified, call `resolve` with the same `dedup_key`. Do not send a new
  notify to say "fixed".

## Quiet hours

Some levels hold their messages during the human's quiet hours: the result says `held` and the
message goes out when they end. That is intended. Do not raise the level to get around it.

## Confirm levels

A level marked `confirm: true` in `levels` needs the argument `confirm` set to the level name.
Without it the call is refused (exit 64) and nothing is sent. Pass it only when this really is
that loud. Do not pass it just to get a refusal out of the way. In a loop, pass it on every pass,
because the guard runs before the dedup decision: a repeat without it is refused (64).

## Reading the result

Every result is one object with `exit`.

- **0**: done. Carry on.
- **75**: queued. The message is safe and nothing was lost. Follow `next`, bounded by
  `attempts_left`. With a shell, wait `after_seconds` and run `next.do` exactly as given. With
  only these tools, wait `after_seconds`, then call `status`, which first sends what is due: the
  message is delivered when its `id` is in neither `queued` nor `dead` and `inflight` is 0; if it
  is in `dead`, treat it as 69 (not reached, tell the human). For a `resolve` that exited 75, call
  `resolve` again with the same `dedup_key`. If the last allowed try still exits 75, or the id is
  still in `queued`, tell the human in your session. Never re-send the message and never change the key.
- **64**: your call is wrong. Read `error.what`, `error.valid` and `error.fix`, fix the call and
  try again.
- **69**: every channel refused it for good. Stop. Retrying cannot help. Tell the human in your
  session.
- **78**: the config or a secret is broken, and only the human can fix it. Stop. Read `error.fix`
  and tell the human, quoting it. Do not try to edit the config.
- **74**: the local store failed. Stop and tell the human in your session.
- **70** and other codes: stop and tell the human in your session.

For 69, 74, 78, 70 and an exhausted 75 the human has not been reached. Say so plainly: what you
tried to tell them, the ask and the error text.

## Warnings

A result may carry `warnings`, for example that a stored secret is short (under 12 bytes), so it
is not redacted from messages. That is about the human's setup, not your message. Tell the human
once in your session, then carry on. Never page or notify about a warning.
