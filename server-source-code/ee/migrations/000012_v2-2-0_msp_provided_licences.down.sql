DROP TABLE IF EXISTS msp_fleet_licence_requests;
DROP TABLE IF EXISTS msp_fleet_family;
DROP TABLE IF EXISTS msp_fleet_licences;
ALTER TABLE msp_fleet_homes DROP COLUMN IF EXISTS home_told;
ALTER TABLE msp_fleet_homes DROP COLUMN IF EXISTS cluster_id;
ALTER TABLE msp_fleet_members DROP COLUMN IF EXISTS licence_secret_hash;
ALTER TABLE msp_fleet_members DROP COLUMN IF EXISTS licence_included;
ALTER TABLE msp_fleet_codes DROP COLUMN IF EXISTS licence_included;
ALTER TABLE msp_fleet_clients DROP COLUMN IF EXISTS provide_licence;
