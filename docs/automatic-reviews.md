# Automatic Gitea reviews and Feishu notifications

This fork of [JO3QMA/ocr-mng](https://github.com/JO3QMA/ocr-mng) uses the [Alibaba Open Code Review CLI](https://github.com/alibaba/open-code-review). It adds Gitea subpath compatibility, automatic revision tracking, incremental review and optional Feishu topics with member mentions.

Build from the `main` branch on Linux amd64. Copy `.env.example` to `.env`, replace the sample administrator password and encryption key with independent random values, and run `docker compose up -d --build`. The manager listens at [localhost](http://127.0.0.1:8088/). Back up the encryption key with the persistent database. Use TLS or SSH for remote administration.

1. Configure an HTTPS Gitea host, including any URL prefix, and a service account that can read the target repository and comment on its PRs.
2. Configure a tool-capable model, enable it and select a default model in Settings. The configured provider receives repository context. Use only trusted repositories and a suitable model provider.
3. Set **Trigger Label** to `@auto` and enable polling. No actual label is needed. For new repositories, choose whether to skip existing revisions (default in the UI) or queue them as backfills, including drafts. Only the first successful poll consumes the choice. A normal label retains upstream behavior.
4. For threaded notifications, enable a Feishu enterprise app bot, grant message sending and group/member list access, publish it and invite it to a group. Open **飞书通知** and save the shared App ID and App Secret. Each registered repository has its own row. Select a group and optional member, then expand the row to edit events and templates. Changing a group clears the mention for that row only. Refresh the directory after inviting the bot to another group. Save each row separately. You can enter a chat ID and app-specific member Open ID manually. Enable the rule and save it.
5. For each matching review the bot posts one message. With threads enabled it replies to the returned message ID with `reply_in_thread` and mentions the selected member there. With threads off the mention appears in the root message. Templates support `{result}`, `{reason}`, `{run}`, `{repo}`, `{pr}`, `{link}`, `{status}` and `{count}`. An unknown count appears as “—”. Changing App ID suspends old bindings until reconfigured. Alternatively, use the signed custom webhook in repository settings for plain messages. Each repository uses one delivery method.

The service stores the last attempted head separately from the successful diff base. Failed revisions require a manual retry or another push. Polling coalesces rapid changes. A non-descendant head falls back to a full review. The manager rechecks the current head before commenting, suppresses exact repeat findings and never approves in automatic mode. Notification delivery is best effort. Run one manager per SQLite database.

## Skips and failure alerts

Merged and closed PRs end as **Skipped**. A queued automatic review overtaken by a push or a review whose head or target branch changed before publication ends as **Superseded**. Neither outcome sends a Feishu message or advances the successful diff base. The next poll can queue a new head. Previous run history is preserved.

A failed API request alone does not prove that a PR was closed. Failure alerts include the run number and a short diagnosis when recognized. Raw API responses, code and CLI logs stay out of chat. For unknown errors, inspect the run detail page. Custom root messages without a result or reason field receive a diagnosis on a new line.

## Open PRs and backfills

Open **Review Runs → Open PRs** to inspect the last successful listing. Filter by repository, status, draft state and PR update time. A recorded version without retained run history is shown separately from a verified success. Disabled repositories retain the last snapshot. A successful poll drops closed PRs.

Select eligible PRs and choose **Preview backfill**. Check the revisions and Feishu routes before confirming. Each full review can incur model charges and post a comment. The server checks the live PR and rejects the batch if any target is closed, changed, busy or already reviewed. Use the run detail page to retry a failed revision.

New work and individual manual requests have priority. Batched backfills use at most one slot across all repositories. The global limit and one active run per repository still apply. Saving Settings and each polling tick recheck pending work. Reducing concurrency leaves running reviews intact.

For upstream functionality, see the [English guide](../README.en.md).
