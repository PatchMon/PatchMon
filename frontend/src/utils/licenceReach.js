import { licenseAPI } from "./api";

const BLOCKED = ["off", "bad_address", "no_answer", "untrusted"];

export const checkLicenceReach = async () => {
	try {
		return (await licenseAPI.getReach()).data?.state ?? null;
	} catch {
		return null;
	}
};

export const isReachBlocked = (state) => BLOCKED.includes(state);

const addressText = (service) =>
	service?.host
		? `${service.host} (${service.scheme}, port ${service.port})`
		: null;

export const serviceAddress = (status) =>
	addressText(status?.services?.licence) ?? "the PatchMon licence service";

export const cveAddress = (status) => addressText(status?.services?.cve);

export const cveAlsoText = (status) => {
	const address = cveAddress(status);
	return address ? `For CVE scanning, also allow ${address}.` : null;
};

export const offlineCveText = (status) => {
	const address = cveAddress(status);
	return address
		? `An offline file covers the licence only: CVE scanning still needs this server to reach ${address}, and an API key (CVEAPI_API_KEY).`
		: null;
};

const UNREACHABLE = "This server can't reach the licence service";

const APPLY =
	"and apply the change (with Docker Compose: docker compose up -d server).";

export const reachText = (state, status) => {
	const address = serviceAddress(status);
	const allow = `For the licence, allow outbound connections from this server to ${address}.`;
	return (
		{
			off: {
				title: UNREACHABLE,
				reason:
					"Contact with the licence service is turned off on this server (PATCHMON_LICENSE_ONLINE=off).",
				todo: `${allow} Then remove PATCHMON_LICENSE_ONLINE from the server's environment ${APPLY}`,
			},
			bad_address: {
				title: UNREACHABLE,
				reason:
					"PATCHMON_LICENSE_SERVER_URL is set to an address this server can't use. It must start with https://.",
				todo: `${allow} Then remove PATCHMON_LICENSE_SERVER_URL from the server's environment ${APPLY}`,
			},
			no_answer: {
				title: UNREACHABLE,
				reason: `This server got no answer from ${address}. It may have no internet access, or a firewall may block the address.`,
				todo: `${allow} If the server reaches the internet through a proxy, set HTTPS_PROXY in its environment, or check that the proxy works.`,
			},
			untrusted: {
				title: UNREACHABLE,
				reason: `This server doesn't trust the certificate it gets for ${address}. A firewall or proxy may be inspecting the traffic.`,
				todo: `Exclude ${address} from HTTPS inspection for this server.`,
			},
			clock: {
				title: "This server can't connect securely to the licence service",
				reason: `The certificate of ${address} isn't valid at this server's date and time. The server's clock may be wrong.`,
				todo: "Check the date and time on this server and correct them if needed.",
			},
			failing: {
				title: "The licence service isn't working right now",
				reason: `${address} answered with an error.`,
				todo: "Wait a few minutes.",
			},
		}[state] ?? null
	);
};

export const isUnreachableError = (error) =>
	error?.response?.data?.code === "license_server_unreachable";

export const ONLY_WAY =
	"Offline licences aren't available yet, so connecting this server to the licence service is the only way to install a licence.";

export const OFFLINE_FREE =
	"Offline files come with a paid licence, not with the free one.";
