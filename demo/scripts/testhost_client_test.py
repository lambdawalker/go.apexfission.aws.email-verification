"""Check operator routing and session safety.

Exercise retries, legacy sessions and worker ticks. Reject changed recipients,
mismatched deployments and insecure session permissions.
"""

import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('client', Path(__file__).with_name('testhost-client.py'))
client = importlib.util.module_from_spec(spec)
spec.loader.exec_module(client)


class ClientTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.session = Path(self.tmp.name) / 'session.json'
        self.outputs = Path(self.tmp.name) / 'outputs.json'
        self.values = {'testHost' + action.title() + 'Function': action + '-function'
                       for action in ['start', 'confirm', 'status', 'email', 'signing', 'acceptance', 'cleanup']}
        self.outputs.write_text(json.dumps(self.values))
        self.calls = []

    def run_action(self, action, *extra):
        args = ['client', action, '--outputs', str(self.outputs), '--session', str(self.session), *extra]
        def invoke(function, payload):
            self.calls.append((function, payload.copy()))
            return {'state': 'ok'}
        with patch('sys.argv', args), patch.object(client, 'invoke', invoke), \
                patch.object(client.getpass, 'getpass', return_value='123456'), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            client.main()

    def test_flow_routes_and_retries_preserve_authorization(self):
        self.run_action('start', '--email', 'tester@example.com')
        session = self.session.read_text()
        self.run_action('start')
        self.run_action('confirm')
        self.run_action('status')
        self.assertEqual(['start-function', 'start-function', 'confirm-function', 'status-function'],
                         [function for function, _ in self.calls])
        self.assertEqual(session, self.session.read_text())
        self.assertEqual(self.calls[0][1], self.calls[1][1])
        self.assertEqual(1, len({payload['operation'] for _, payload in self.calls}))
        self.assertEqual('123456', self.calls[2][1]['code'])
        self.assertNotIn('secret', self.calls[3][1])

    def test_background_tasks_route_tick_without_session(self):
        for action in ['email', 'signing', 'acceptance', 'cleanup']:
            self.run_action(action)
            self.assertEqual((action + '-function', {'action': 'tick'}), self.calls[-1])
        self.assertFalse(self.session.exists())

    def test_changed_api_binding_or_recipient_rejected(self):
        self.run_action('start', '--email', 'tester@example.com')
        original = self.session.read_text()
        with self.assertRaises(SystemExit):
            self.run_action('start', '--email', 'someone@example.com')
        self.values['testHostConfirmFunction'] = 'another-stack-confirm'
        self.outputs.write_text(json.dumps(self.values))
        with self.assertRaises(SystemExit):
            self.run_action('confirm')
        self.assertEqual(1, len(self.calls))
        self.assertEqual(original, self.session.read_text())

    def test_missing_output_never_creates_session(self):
        self.outputs.write_text('{}')
        with self.assertRaises(SystemExit):
            self.run_action('start', '--email', 'tester@example.com')
        self.assertFalse(self.calls)
        self.assertFalse(self.session.exists())

    def test_legacy_session_preserves_pending_authorization(self):
        self.run_action('start', '--email', 'tester@example.com')
        old = json.loads(self.session.read_text())
        del old['functions']
        old['function'] = 'start-function'
        self.session.write_text(json.dumps(old))
        self.run_action('confirm')
        upgraded = json.loads(self.session.read_text())
        for field in ['operation', 'secret', 'challenge', 'authorized_at']:
            self.assertEqual(old[field], upgraded[field])
        self.assertEqual('confirm-function', self.calls[-1][0])
        self.assertEqual('start-function', upgraded['functions']['start'])

    @unittest.skipUnless(os.name == 'posix', 'POSIX permissions')
    def test_public_session_rejected(self):
        self.run_action('start', '--email', 'tester@example.com')
        self.session.chmod(0o644)
        with self.assertRaises(SystemExit):
            self.run_action('confirm')
        self.assertEqual(1, len(self.calls))


if __name__ == '__main__':
    unittest.main()
