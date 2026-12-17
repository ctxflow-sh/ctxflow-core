# Security policy

## Supported versions

| Version                                                                       | Supported                                                    |
| ----------------------------------------------------------------------------- | ------------------------------------------------------------ |
| The latest release of the self-hosted image `ghcr.io/ctxflow-sh/ctxflow-core` | Yes                                                          |
| The hosted service at `app.ctxflow.sh`                                        | Yes                                                          |
| Older releases                                                                | No. Upgrade to the latest release before you report an issue |

## Report a vulnerability

Do not open a public issue, discussion or pull request for a vulnerability.

Report it privately in one of these ways:

- **GitHub:** open the [Security tab of this repository](https://github.com/ctxflow-sh/ctxflow-core/security) and select **Report a vulnerability**.
- **Email:** [oscar@ctxflow.sh](mailto:oscar@ctxflow.sh), with "Security" in the subject.

Include:

- the version, and whether you found it on a self-hosted instance or on the hosted service,
- what an attacker can do, and under which conditions,
- the steps to reproduce it, or a proof of concept,
- your name or handle, if you want to be credited.

## What happens next

1. We confirm that we received your report within 5 working days.
2. We investigate, and we tell you if we accept the issue and how we plan to fix it.
3. We release the fix, publish a GitHub security advisory and credit you, unless you ask us not to.

Keep the details private until the fix is released. If we cannot agree on a date, we publish no later than 90 days after your report.

## Rules for testing

- Test on your own self-hosted instance when you can.
- On the hosted service, use only accounts and organizations that you own. Do not access, change or delete data of other users. If you reach such data by accident, stop, do not keep a copy, and tell us in your report.
- Do not run denial-of-service tests, load tests or automated scans that degrade the hosted service.
- Do not use social engineering or physical attacks.

We will not take legal action against research that follows these rules and this policy.

## Scope

In scope: the code of this repository, the self-hosted image built from it, and the hosted service.

Out of scope:

- The OpenTelemetry SDKs and the collector of ctxflow. Report those issues as described in the [security policy of ctxflow-edge](https://github.com/ctxflow-sh/ctxflow-edge/security/policy).
- Vulnerabilities in a third-party dependency that ctxflow does not reach in practice. Report them to that project.
