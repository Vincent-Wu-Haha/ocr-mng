# Automatic Gitea reviews and Feishu notifications

This fork of [JO3QMA/ocr-mng](https://github.com/JO3QMA/ocr-mng) uses the [Alibaba Open Code Review CLI](https://github.com/alibaba/open-code-review). It adds Gitea subpath compatibility, automatic revision tracking, incremental review and optional Feishu topics with member mentions.

Build from the `auto-review` branch on Linux amd64. Copy `.env.example` to `.env`, replace the sample administrator password and encryption key with independent random values, and run `docker compose up -d --build`. The manager listens at [localhost](http://127.0.0.1:8088/). Back up the encryption key with the persistent database. Use TLS or SSH for remote administration.

1. Configure an HTTPS Gitea host, including any URL prefix, and a service account that can read the target repository and comment on its PRs.
2. Configure a tool-capable model, enable it and select a default model in Settings. The configured provider receives repository context. Use only trusted repositories and a suitable model provider.
3. Set **Trigger Label** to `@auto` and enable polling. No actual label is needed. Every open PR, including drafts, is eligible on the first poll. A normal label retains upstream behavior.
4. For threaded notifications, enable a Feishu enterprise app bot, grant message sending and group/member list access, publish it and invite it to a group. Open **飞书通知** and save the shared App ID and App Secret. Each registered repository has its own row. Select a group and optional member, then expand the row to edit events and templates. Changing a group clears the mention for that row only. Refresh the directory after inviting the bot to another group. Save each row separately. You can enter a chat ID and app-specific member Open ID manually. Enable the rule and save it.
5. For each matching review the bot posts one message. With threads enabled it replies to the returned message ID with `reply_in_thread` and mentions the selected member there. With threads off the mention appears in the root message. Templates support `{repo}`, `{pr}`, `{link}`, `{status}` and `{count}`. An unknown count appears as “—”. Changing App ID suspends old bindings until reconfigured. Alternatively, use the signed custom webhook in repository settings for plain messages. Each repository uses one delivery method.

The service stores the last attempted head separately from the successful diff base. Failed revisions require a manual retry or another push. Polling coalesces rapid changes. A non-descendant head falls back to a full review. The manager rechecks the current head before commenting, suppresses exact repeat findings and never approves in automatic mode. Notification delivery is best effort. Run one manager per SQLite database.

For upstream functionality, see the [English guide](../README.en.md).
