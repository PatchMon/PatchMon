UPDATE user_sessions SET refresh_token = encode(sha256(convert_to(refresh_token, 'UTF8')), 'hex')
WHERE refresh_token !~ '^[0-9a-f]{64}$';
