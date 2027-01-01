-- A rule that an admin gave other events or another destination is theirs now.
DELETE FROM notification_routes r
USING (VALUES ('default-api-credential-created', 'api_credential_created'), ('default-mcp-client-added', 'mcp_client_added')) AS e(route_id, event_type)
WHERE r.id = e.route_id AND r.destination_id = 'internal-alerts' AND r.event_types = jsonb_build_array(e.event_type);

DELETE FROM alert_config WHERE id IN ('default-api-credential-created', 'default-mcp-client-added');
