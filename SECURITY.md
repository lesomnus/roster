# Security

## Report a problem privately

Contact the maintainer at the email address on their commits. If GitHub
offers **Report a vulnerability** for this repository, you can use that form.
Include the affected version and the impact. Keep credentials, personal
data, private findings and deployment details out of issues and pull requests.
Never send a working credential with a report.

## Who reviews alerts

The repository owner (@lesomnus) owns triage. Before an absence, agree on
a backup privately and verify that person can read the relevant alerts.
Check [notification preferences](https://github.com/settings/notifications)
and confirm delivery privately when a real alert arrives. Respond to exposed
credentials and urgent advisories immediately. Review new alerts each working
day. Check coverage weekly, before a release and after permission changes.

### Check coverage

From a checkout, use GitHub CLI authenticated as a maintainer, with `jq`
installed. Run this locally so CI needs no administrative token.

```sh
./scripts/check-security.sh
```

The script reads repository metadata, checks access to alert feeds with
HTTP HEAD and checks the default branch's current revision. It never prints
an alert body. A nonzero exit means coverage needs attention. If a run is
pending, wait for it and check again. A failed run, a disabled feature and
an inaccessible feed each need follow-up. Record zero findings only after
confirming coverage and reviewing the corresponding feed.

In [Security and quality](https://github.com/lesomnus/roster/security),
verify the following.

- **Dependencies.** Check that `go.mod`, `ts/package-lock.json` and
  `npm/package-lock.json` are indexed and Dependabot alerts are accessible.
  [Renovate](renovate.json) owns update PRs. Keep Dependabot security update
  PRs off. Check that Renovate can read Dependabot alerts. Review advisories
  without a fix as well as the [update dashboard](https://github.com/lesomnus/roster/issues/129).
- **Secrets.** Check secret scanning, repository push protection and access
  to alerts. [GitHub scans the repository's history](https://docs.github.com/en/code-security/concepts/secret-security/secret-scanning),
  including `main`. Check the latest Git scan where
  [scan history](https://docs.github.com/en/rest/secret-scanning/secret-scanning#get-secret-scanning-scan-history-for-a-repository)
  is available. That API requires GitHub Advanced Security. Without access,
  record the settings and feed checks, note the missing history and confirm
  notification delivery separately. Never commit a credential to test this.
- **Code.** Check that CodeQL default setup currently selects Go and
  JavaScript/TypeScript and both analyses completed for the current commit
  on `main`. A past analysis can still be listed after a language is
  deselected. GitHub accepts [either `javascript` or `typescript`](https://docs.github.com/en/code-security/reference/code-scanning/workflow-configuration-options#languages-to-be-analyzed)
  as an alias for `javascript-typescript`. Open a recent pull request's
  Checks tab and verify the analysis for both languages at the reviewed
  revision. Read findings before deciding how to proceed. A green workflow
  alone says nothing about the number of open alerts.

Keep a private record of the date, revision, reviewer, result, response owner
and follow-up date. When a feature or permission is unavailable, record the
gap, owner and temporary check. Use a manual dependency review, a local
redacted secret scan or focused code review as appropriate until the
maintainer restores access and verifies a new run. Public confirmation can
link to successful checks without disclosing the findings.

### Respond to a credential alert

1. Restrict the discussion to the maintainer and the credential owner.
   Identify the provider and affected environments without copying the
   value into chat, tickets or logs.
2. Revoke the exposed credential at its source promptly. Issue a replacement
   with the minimum permissions needed, update the secret store and reload
   each consumer. Verify the replacement works and the old credential is
   inactive. Removing a line from Git leaves existing copies in circulation.
3. Review provider access logs for misuse, contain any affected sessions
   and coordinate any necessary history cleanup privately. Close the alert
   only after recording the evidence and resolution. Document the reasoning
   for any false positive or push protection bypass.
