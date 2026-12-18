#!/usr/bin/env python3
"""Invoke the demo Lambdas directly with IAM credentials.

Keep secret A and the original authorization in a private local session so
retries can resume the same verification.
"""

import argparse
import base64
from datetime import datetime, timezone
import getpass
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile


def random_id():
    return base64.urlsafe_b64encode(secrets.token_bytes(32)).decode().rstrip('=')


def invoke(function, payload):
    with tempfile.TemporaryDirectory(prefix='email-verification-') as directory:
        request = Path(directory) / 'request.json'
        response = Path(directory) / 'response.json'
        request.write_text(json.dumps(payload))
        request.chmod(0o600)
        result = subprocess.run(['aws', 'lambda', 'invoke', '--function-name', function,
                                 '--invocation-type', 'RequestResponse', '--payload',
                                 'fileb://' + str(request), str(response)],
                                capture_output=True, text=True)
        if result.returncode:
            raise RuntimeError('AWS invocation failed. Check your profile, region and InvokeFunction permission.')
        if json.loads(result.stdout).get('FunctionError'):
            raise RuntimeError('Test host failed. Check its CloudWatch logs; no request secrets are logged by the host.')
        return json.loads(response.read_text())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    api_actions = ['start', 'confirm', 'status']
    parser.add_argument('action', choices=api_actions + ['email', 'signing', 'acceptance', 'cleanup'])
    parser.add_argument('--outputs', type=Path, required=True,
                        help='JSON file from pulumi stack output --json for this deployment')
    parser.add_argument('--email', help='Recipient for this verification request; required for start')
    parser.add_argument('--session', type=Path, default=Path('.testhost/session.json'))
    args = parser.parse_args()
    outputs = json.loads(args.outputs.read_text())
    needed = api_actions if args.action in api_actions else [args.action]
    functions = {action: outputs.get('testHost' + action.title() + 'Function') for action in needed}
    if any(not isinstance(value, str) or not value.strip() for value in functions.values()):
        parser.error('Outputs must contain the dedicated function names. Export fresh stack outputs after deployment.')
    function = functions[args.action]
    if args.action not in api_actions:
        print(json.dumps(invoke(function, {'action': 'tick'})))
        return
    if args.action == 'start' and not args.session.exists():
        if not args.email:
            parser.error('--email is required for start')
        secret = random_id()
        session = {'functions': functions, 'email': args.email, 'operation': random_id(),
                   'secret': secret, 'authorized_at': datetime.now(timezone.utc).isoformat(),
                   'challenge': base64.urlsafe_b64encode(hashlib.sha256(secret.encode()).digest()).decode().rstrip('=')}
        args.session.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        # Never overwrite an existing authorization or reset its original deadline.
        fd = os.open(args.session, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, 'w') as handle:
            json.dump(session, handle)
    if args.session.is_symlink() or not args.session.is_file():
        parser.error('Use an existing regular session file, or start a new flow.')
    if os.name == 'posix' and args.session.stat().st_mode & 0o077:
        parser.error('Session file must be private: chmod 600 SESSION')
    session = json.loads(args.session.read_text())
    if args.email and session['email'] != args.email:
        parser.error('Session belongs to another recipient. Use a new session path.')
    if 'functions' not in session:
        # The previous API function is adopted by start. Preserve in-flight
        # authorization while binding the newly deployed confirm/status functions.
        if session.get('function') != functions['start']:
            parser.error('Legacy session belongs to another deployment. Use its original stack outputs.')
        session['functions'] = functions
        del session['function']
        with tempfile.NamedTemporaryFile(mode='w', dir=args.session.parent, delete=False) as handle:
            replacement = Path(handle.name)
            try:
                json.dump(session, handle)
                handle.flush()
                os.fsync(handle.fileno())
            except BaseException:
                replacement.unlink(missing_ok=True)
                raise
        try:
            os.replace(replacement, args.session)
        finally:
            replacement.unlink(missing_ok=True)
    if session['functions'] != functions:
        parser.error('Session belongs to another deployment. Use its original stack outputs.')
    payload = {'action': args.action, 'operation': session['operation']}
    if args.action == 'start':
        payload.update({key: session[key] for key in ['email', 'challenge', 'authorized_at']})
    elif args.action == 'confirm':
        payload.update(secret=session['secret'], code=getpass.getpass('Email code: ').strip())
    print(json.dumps(invoke(function, payload)))


if __name__ == '__main__':
    try:
        main()
    except (RuntimeError, OSError, ValueError, KeyError) as error:
        raise SystemExit(str(error))
