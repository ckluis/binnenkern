# Security and privacy

This preview has no independent security certification or published support window. Do not put real customer records in the examples. No private reporting address is bundled with this checkout. Once enabled, use [private vulnerability reporting](https://github.com/ckluis/binnenkern/security/advisories/new) on the official repository. Verify the owner and repository before sending any report. Otherwise request a private channel from the maintainer before sharing details. Keep credentials, tenant names, raw traces and customer data out of public issues.

## Trust boundaries for operators

- Treat the local preview as a single trusted editor. Production identity, TLS, proxy host validation and rate limiting belong to the deployment. Check the tenant binding, role, record visibility and action eligibility as separate conditions. Never expose the loopback listener directly. Applications can keep [their own sign-ins](docs/GUIDE.md#people-who-sign-in-with-a-password). These can ask a role for a passkey after the password, which you should do for administrators. They count wrong attempts by the address that the proxy adds.
- Treat Go handlers, template authors, deployment files and catalog publishers as trusted. Deploy changes with review and rollback. A custom operation runs inside the process. A receipt records intended inputs. The agent host controls human confirmation.
- Separate database privileges, identity directories and key material by tenant. A process compromise can affect all deployments it can reach. A shared cluster can suffer noisy neighbors. Use dedicated infrastructure where the contract requires it.
- Classify fields before import. Review API, tool, export and history behavior. Free text can contain unexpected personal data. Configure strict text handling where needed. Restrict diagnostic access, retain only what is necessary and verify deletion after restores. Wireframe replay requires tenant enablement, user opt-in on an eligible page and a named administrator with a replay grant.
- Before a pilot, test cross-tenant denial, credential revocation, offline restore and erasure reconciliation, stale writes, queue recovery and retention under load. See [the operations guide](docs/GUIDE.md) and [verification map](tests/VERIFICATION.md).

Before public distribution, designate a private intake channel, a responsible maintainer and an update process. Publish supported versions and remediation instructions alongside each release.
