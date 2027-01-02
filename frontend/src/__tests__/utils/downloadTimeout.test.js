import { afterEach, describe, expect, it, vi } from "vitest";
import api, {
	agentFileAPI,
	agentVersionAPI,
	LARGE_DOWNLOAD_TIMEOUT_MS,
} from "../../utils/api";

const downloads = [
	["agentFileAPI.download", () => agentFileAPI.download()],
	[
		"agentFileAPI.downloadMacOSPackage",
		() => agentFileAPI.downloadMacOSPackage(),
	],
	[
		"agentVersionAPI.download",
		() => agentVersionAPI.download("amd64", "linux"),
	],
];

describe("large file downloads", () => {
	afterEach(() => vi.restoreAllMocks());

	it("keeps the short default for normal API calls", () => {
		expect(api.defaults.timeout).toBe(10000);
		expect(LARGE_DOWNLOAD_TIMEOUT_MS).toBeGreaterThanOrEqual(5 * 60 * 1000);
	});

	it.each(downloads)("%s overrides the default timeout", (_name, call) => {
		const get = vi.spyOn(api, "get").mockResolvedValue({ data: new Blob() });
		call();
		const config = get.mock.calls[0][1];
		expect(config.responseType).toBe("blob");
		expect(config.timeout).toBe(LARGE_DOWNLOAD_TIMEOUT_MS);
	});
});
