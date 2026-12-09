import { defineMessages } from '../i18n/index.ts'

// The results of a connection test (POST /api/accounts/test, and an account's check_code), in words for people.
// checks.json has the codes of internal/remote with English texts (written by internal/control's TestServerTexts);
// servertexts.test.ts checks that every code is here with the same values.
export const CHECK_TEXTS = defineMessages({
  auth: { defaultMessage: 'The server didn’t accept the user name or password.' },
  blocked_address: { defaultMessage: 'The server is in a private or local network, which OwnBridge may not connect to.' },
  cert_pin_mismatch: { defaultMessage: 'The server shows another certificate than the one you trusted. If you didn’t expect this, don’t trust it.' },
  cert_untrusted: { defaultMessage: 'The server’s certificate isn’t valid for this server name or isn’t signed by a known authority.' },
  connect: { defaultMessage: 'No connection to the server could be made, or it broke off. Check the server name and the port.' },
  dns: { defaultMessage: 'The server name couldn’t be found. Check it for typos.' },
  not_found: { defaultMessage: 'No calendars or address books were found at this address.' },
  protocol: { defaultMessage: 'The server didn’t answer like a mail, calendar or contacts server. Check the server name and the port.' },
  starttls_missing: { defaultMessage: 'The server doesn’t offer a secure connection on this port, so OwnBridge won’t send your password to it.' },
  timeout: { defaultMessage: 'The server didn’t answer in time.' },
  tls: { defaultMessage: 'A secure connection couldn’t be set up. Check the port and the kind of security.' },
  too_large: { defaultMessage: 'The server sent more than OwnBridge accepts.' },
})
