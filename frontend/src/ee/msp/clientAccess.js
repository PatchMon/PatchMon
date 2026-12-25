export const CLIENT_ACCESS_REFUSED_EVENT = "msp:client-access-refused";

const refusedCodes = ["msp_not_licensed"];
const refusedAccountCodes = [...refusedCodes, "client_scope"];

export const noteClientRefusal = (status, data, codes = refusedCodes) => {
	if (status !== 403 || !codes.includes(data?.code)) return;
	window.dispatchEvent(new CustomEvent(CLIENT_ACCESS_REFUSED_EVENT));
};

// For routes every client user may call, so out of scope there means the account has no client.
export const noteClientAccountRefusal = async (response) => {
	if (response.status !== 403) return;
	try {
		const data = await response.clone().json();
		noteClientRefusal(response.status, data, refusedAccountCodes);
	} catch {}
};
