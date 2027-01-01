DELETE FROM notification_routes WHERE id IN ('default-api-credential-created', 'default-mcp-client-added');
DELETE FROM alert_config WHERE id IN ('default-api-credential-created', 'default-mcp-client-added');
