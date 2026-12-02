import { hostOsType } from "./windowsPatching";

const FETCH_BATCH = 10;

const toPresetHost = (host) => ({
	id: host.id,
	friendly_name: host.friendly_name,
	hostname: host.hostname,
	os_type: hostOsType(host),
});

/**
 * Turn selected host ids into PatchWizard presetHosts. A selection can span
 * table pages (or come from the URL), so hosts that are not loaded are fetched:
 * the wizard needs each host's OS to offer Windows options, and a host that is
 * merely off-page must not be skipped silently.
 *
 * Returns the hosts in selection order plus the ids that no longer exist. Any
 * other fetch failure rejects, so the caller never opens the wizard with part
 * of the selection missing.
 */
export const resolvePatchHosts = async (
	selectedIds,
	loadedHosts,
	fetchHost,
) => {
	const byId = new Map();
	for (const host of loadedHosts || []) byId.set(host.id, host);

	const unloaded = selectedIds.filter((id) => !byId.has(id));
	const missing = [];
	for (let i = 0; i < unloaded.length; i += FETCH_BATCH) {
		await Promise.all(
			unloaded.slice(i, i + FETCH_BATCH).map(async (id) => {
				try {
					byId.set(id, await fetchHost(id));
				} catch (err) {
					if (err?.response?.status !== 404) throw err;
					missing.push(id);
				}
			}),
		);
	}

	return {
		hosts: selectedIds
			.filter((id) => byId.has(id))
			.map((id) => toPresetHost(byId.get(id))),
		missing,
	};
};
