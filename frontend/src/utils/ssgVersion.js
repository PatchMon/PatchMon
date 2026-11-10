const parts = (v) =>
	String(v)
		.trim()
		.split(".")
		.map((p) => Number.parseInt(p, 10) || 0);

// Mirrors the server's ssg-update-check comparison, so the UI flags exactly the hosts the server will push to.
export const ssgContentBehind = (hostVersion, serverVersion) => {
	if (!serverVersion || !String(serverVersion).trim()) return false;
	if (!hostVersion || !String(hostVersion).trim()) return true;
	const a = parts(hostVersion);
	const b = parts(serverVersion);
	for (let i = 0; i < Math.min(a.length, b.length); i++) {
		if (a[i] !== b[i]) return a[i] < b[i];
	}
	return a.length < b.length;
};
