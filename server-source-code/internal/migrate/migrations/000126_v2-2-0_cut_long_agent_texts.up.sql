-- Texts stored before the server limited what an agent sends. octet_length reads no large value, so rows within the limits cost little.
UPDATE hosts SET
    hostname = left(hostname, 255), ip = left(ip, 512), os_type = left(os_type, 512), os_version = left(os_version, 512),
    architecture = left(architecture, 512), agent_version = left(agent_version, 512), cpu_model = left(cpu_model, 512),
    gateway_ip = left(gateway_ip, 512), kernel_version = left(kernel_version, 512), installed_kernel_version = left(installed_kernel_version, 512),
    selinux_status = left(selinux_status, 512), system_uptime = left(system_uptime, 512), reboot_reason = left(reboot_reason, 1024),
    package_manager = left(package_manager, 512), machine_id = left(machine_id, 512)
WHERE GREATEST(octet_length(hostname), octet_length(ip), octet_length(os_type), octet_length(os_version), octet_length(architecture),
    octet_length(agent_version), octet_length(cpu_model), octet_length(gateway_ip), octet_length(kernel_version),
    octet_length(installed_kernel_version), octet_length(selinux_status), octet_length(system_uptime), octet_length(reboot_reason),
    octet_length(package_manager), octet_length(machine_id)) > 4096;

UPDATE hosts SET compliance_scanner_status = compliance_scanner_status - 'install_events'
WHERE pg_column_size(compliance_scanner_status) > 2048 AND octet_length(compliance_scanner_status::text) > 1048576;

UPDATE repositories SET name = left(name, 512) WHERE octet_length(name) > 2048;

UPDATE packages SET description = left(description, 131072) WHERE octet_length(description) > 524288;

UPDATE docker_containers SET labels = NULL WHERE pg_column_size(labels) > 2048 AND octet_length(labels::text) > 262144;

UPDATE docker_volumes SET labels = NULL WHERE pg_column_size(labels) > 2048 AND octet_length(labels::text) > 262144;
UPDATE docker_volumes SET options = NULL WHERE pg_column_size(options) > 2048 AND octet_length(options::text) > 262144;
UPDATE docker_networks SET labels = NULL WHERE pg_column_size(labels) > 2048 AND octet_length(labels::text) > 262144;
UPDATE docker_networks SET ipam = NULL WHERE pg_column_size(ipam) > 2048 AND octet_length(ipam::text) > 262144;

UPDATE patch_runs SET shell_output = left(shell_output, 1048576) || E'\n[PatchMon keeps 2 MB of a run''s output. The rest was left out here.]\n'
WHERE octet_length(shell_output) > 8388608;
