import { defineMessages } from '../i18n/index.ts'

// The results of a connection test (POST /api/accounts/test, and an account's check_code), in words for people.
// checks.json has the server's English texts; servertexts.test.ts checks that every code is here with the same
// values.
export const CHECK_TEXTS = defineMessages({
  auth_failed: { defaultMessage: 'The server didn’t accept the user name or password.' },
  cert_changed: { defaultMessage: 'The server shows another certificate than the one you trusted. If you didn’t expect this, don’t trust it.' },
  cert_expired: { defaultMessage: 'The server’s certificate has expired.' },
  cert_name: { defaultMessage: 'The server’s certificate isn’t valid for this server name. Check the server name.' },
  cert_untrusted: { defaultMessage: 'The server’s certificate isn’t signed by a known authority.' },
  dns: { defaultMessage: 'The server name couldn’t be found. Check it for typos.' },
  not_found: { defaultMessage: 'Nothing was found at this address.' },
  private_address: { defaultMessage: 'The server is in a private network, which OwnBridge may not connect to.' },
  protocol: { defaultMessage: 'The server didn’t answer like a mail, calendar or contacts server. Check the server name and port.' },
  refused: { defaultMessage: 'The server refused the connection. Check the port.' },
  timeout: { defaultMessage: 'The server didn’t answer in time.' },
  tls_failed: { defaultMessage: 'A secure connection couldn’t be set up. Check the port and the kind of security.' },
  tls_missing: { defaultMessage: 'The server doesn’t offer a secure connection, so OwnBridge won’t send your password to it.' },
  unknown: { defaultMessage: 'The connection failed.' },
})
