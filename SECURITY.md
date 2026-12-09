# Security

OwnBridge holds the passwords of people's mail accounts and lets AI
programs read and send their mail, so security reports are very welcome.

## Reporting a vulnerability

Please report it privately through GitHub: open the
[**Security** tab](https://github.com/ownlabs-dev/ownbridge/security) of this
repository and choose **Report a vulnerability**. The report stays private
between you and the maintainers.

**Please do not open a public issue, pull request or discussion** for a
vulnerability, and do not test against servers or mail accounts you do not
run or own yourself.

Helpful to include:

- the OwnBridge version (`ownbridge version`) and how it runs (Docker
  Compose, systemd, behind which proxy);
- what an attacker can do and what they need for it (network access only,
  a user account, an access key of a space, a mail they send to the
  account, control of a mail server, …);
- steps to reproduce, ideally against a local test setup
  ([CONTRIBUTING.md](CONTRIBUTING.md#run-it-locally)), or a proof of
  concept;
- whether and when you plan to publish.

Especially interesting: ways to read a stored password, to use an access
or OAuth token beyond its space or rights, to reach addresses in the
server's own network without `-allow-private-hosts`, to make OwnBridge
accept a certificate nobody confirmed, or mail content that makes the
server (not the AI program) do something.

You get an answer as soon as the maintainer can look at it. Fixed issues
are published as a GitHub security advisory with the release that fixes
them, with credit to you if you want it.

## Supported versions

Only the **latest release** gets security fixes. Update to it before
reporting, if you can.

## Bounty

OwnBridge is a small open source project without a bug bounty; there is no
payment for reports.
