# Slack profile events

The [profile worker](profile-sync.md) can refresh an existing Slack member
between scheduled passes. The HTTP listener is off by default. Enable it
on a worker serving one tenant and one Slack workspace.

```sh
roster --as admin profile sync --tenant acme --email-domain example.org \
  --interval 6h --slack-listen 127.0.0.1:4184 --slack-team T123ABC456 \
  --slack-signing-secret-file /run/roster/slack-signing-secret
```

1. Replace the sample workspace ID with the ID of the workspace that
   supplies this tenant's profiles. Mount the Slack app's signing secret
   as a single line readable by the worker. Restart the worker after
   rotating it. Keep the separate bot token in the
   [configured environment variable](profile-sync.md#slack).
2. Route only `POST /slack/events` from a public HTTPS endpoint to this
   listener. Preserve the raw JSON body and the `X-Slack-Signature` and
   `X-Slack-Request-Timestamp` headers. Keep the clock synchronized and
   leave bodies, signatures and credentials out of request logs.
3. Set the Slack app's Events API request URL to that HTTPS endpoint.
   Roster [checks Slack's signature](https://docs.slack.dev/authentication/verifying-requests-from-slack/)
   before answering the [URL challenge](https://docs.slack.dev/reference/events/url_verification/).
   Subscribe to [`user_change`](https://docs.slack.dev/reference/events/user_change/)
   with `users:read`. The initial lookup also requires `users:read.email`.

The listener accepts signed requests within five minutes of the worker's
clock and limits each body to 1 MiB. A change for another workspace is
refused. The worker queues the Slack member ID, then checks the existing
workspace and member association and rereads Slack using the same rules
as a [scheduled pass](profile-sync.md#missing-values-and-errors).
Values in the notification never update a profile directly.

A successful [event acknowledgement](https://docs.slack.dev/apis/events-api/)
confirms receipt. The queue holds up to 64 pending notifications. The
worker remembers the last 256 queued event IDs to suppress retries and
returns 503 when the queue is full. This state lives in memory. Scheduled
passes still find new members and recover from missed events, restarts
and temporary provider failures. To stop listening, remove all three
`--slack-` options and keep `--interval`.
