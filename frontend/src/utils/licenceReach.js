import { licenseAPI } from "./api";

const DEFAULT_HOST = "license.verify.patchmon.cloud";
const BLOCKED = ["off", "bad_address", "no_answer", "untrusted"];

export const checkLicenceReach = async () => {
	try {
		return (await licenseAPI.getReach()).data?.state ?? null;
	} catch {
		return null;
	}
};

export const isReachBlocked = (state) => BLOCKED.includes(state);

export const serviceAddress = (status) =>
	`${status?.online?.host || DEFAULT_HOST}, port ${status?.online?.port || "443"}`;

const UNREACHABLE = "This server can't reach the licence service";

const APPLY =
	"and apply the change (with Docker Compose: docker compose up -d server).";

export const reachText = (state, status) => {
	const address = serviceAddress(status);
	const allow = `Allow outbound HTTPS from this server to ${address}.`;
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
				todo: allow,
			},
			untrusted: {
				title: UNREACHABLE,
				reason: `This server doesn't trust the certificate it gets for ${address}. A firewall or proxy may be inspecting the traffic.`,
				todo: `Exclude ${address} from HTTPS inspection for this server.`,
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
