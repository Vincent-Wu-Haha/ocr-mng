# Automatic Gitea reviews and Feishu notifications

This fork of [JO3QMA/ocr-mng](https://github.com/JO3QMA/ocr-mng) uses the [Alibaba Open Code Review CLI](https://github.com/alibaba/open-code-review). It adds Gitea subpath compatibility, automatic revision tracking, incremental review and optional signed Feishu group notifications.

Build from the `auto-review` branch on Linux amd64. Copy `.env.example` to `.env`, replace the sample administrator password and encryption key with independent random values, and run `docker compose up -d --build`. The manager listens at [localhost](http://127.0.0.1:8088/). Back up the encryption key with the persistent database. Use TLS or SSH for remote administration.

1. Configure an HTTPS Gitea host, including any URL prefix, and a service account that can read the target repository and comment on its PRs.
2. Configure a tool-capable model, enable it and select a default model in Settings. The configured provider receives repository context. Use only trusted repositories and a suitable model provider.
3. Set **Trigger Label** to `@auto` and enable polling. No actual label is needed. Every open PR, including drafts, is eligible on the first poll. A normal label retains upstream behavior.
4. Optionally add a Feishu group bot URL and signing secret in the saved repository's edit page. Messages contain only repository identity, PR number, status, available finding count and a link. Delivery failures are logged without failing the review.

The service stores the last attempted head separately from the successful diff base. Failed revisions require a manual retry or another push. Polling coalesces rapid changes. A non-descendant head falls back to a full review. The manager rechecks the current head before commenting, suppresses exact repeat findings and never approves in automatic mode. Notification delivery is best effort. Run one manager per SQLite database.

For upstream functionality, see the [English guide](../README.en.md).
