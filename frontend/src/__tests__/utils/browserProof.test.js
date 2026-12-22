import { expect, it } from "vitest";
import {
	accountLinkView,
	billingRefusal,
	mainAddress,
} from "../../utils/accountLink";
import { supportRefusal, supportView } from "../../utils/supportTickets";
import errorUnknown from "../fixtures/browser-proof/error-browser-unknown.json";
import errorOther from "../fixtures/browser-proof/error-other-address.json";
import known from "../fixtures/browser-proof/status-known.json";
import linkOff from "../fixtures/browser-proof/status-link-off.json";
import notLinked from "../fixtures/browser-proof/status-not-linked.json";
import otherAddress from "../fixtures/browser-proof/status-other-address.json";
import otherNotLinked from "../fixtures/browser-proof/status-other-address-not-linked.json";
import unknown from "../fixtures/browser-proof/status-unknown.json";
import unknownBillingOnly from "../fixtures/browser-proof/status-unknown-billing-only.json";

const withMe = (status, me) => ({ ...status, me: { ...status.me, ...me } });

it.each([
	["known", known, "figures", "tickets"],
	["unknown", unknown, "browser_unknown", "browser_unknown"],
	[
		"unknown, link ended",
		withMe(unknown, { status: "reconnect" }),
		"browser_unknown",
		"browser_unknown",
	],
	[
		"known, link ended",
		withMe(known, {
			status: "reconnect",
			scopes: [],
			missing: ["billing", "tickets"],
			can_connect: true,
		}),
		"reconnect",
		"reconnect",
	],
	["other address", otherAddress, "other_address", "other_address"],
	[
		"other address, not linked",
		otherNotLinked,
		"other_address",
		"other_address",
	],
	[
		"unknown, only billing switched on",
		unknownBillingOnly,
		"browser_unknown",
		"hidden",
	],
	[
		"other address, only tickets switched on",
		withMe(otherAddress, { available: ["tickets"] }),
		"hidden",
		"other_address",
	],
	[
		"unknown, nothing switched on",
		withMe(unknown, { available: [] }),
		"hidden",
		"hidden",
	],
	[
		"known, tickets still to be added",
		withMe(known, {
			scopes: ["plan", "billing"],
			missing: ["tickets"],
			can_connect: true,
		}),
		"figures",
		"add_tickets",
	],
	["not linked", notLinked, "connect", "connect"],
	["switched off", linkOff, "hidden", "hidden"],
	[
		"linked, browser not named",
		withMe(known, { browser: undefined }),
		"browser_unknown",
		"browser_unknown",
	],
])("shows the right view when %s", (_name, status, billing, support) => {
	expect(accountLinkView(status)).toBe(billing);
	expect(supportView(status)).toBe(support);
});

it.each([errorUnknown, errorOther])("reads the refusal $code", (data) => {
	const error = { response: { status: 403, data } };
	expect(billingRefusal(error)).toBe(data.code);
	expect(supportRefusal(error)).toBe(data.code);
	expect(accountLinkView(known, data.code)).toBe(data.code);
	expect(supportView(known, data.code)).toBe(data.code);
});

it("accepts the server's main address", () => {
	expect(mainAddress(otherAddress.me.main_url)).toBe("https://a.example.test");
});

it.each([undefined, null, "billing tickets"])(
	"promises nothing when the switched-on features read %j",
	(available) => {
		for (const status of [unknown, otherAddress, otherNotLinked]) {
			const doubtful = withMe(status, { available });
			expect(accountLinkView(doubtful)).toBe("hidden");
			expect(supportView(doubtful)).toBe("hidden");
		}
	},
);
