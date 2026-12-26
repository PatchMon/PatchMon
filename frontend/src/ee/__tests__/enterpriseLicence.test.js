import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { expect, it } from "vitest";
import { ENTERPRISE_LICENCE } from "../msp/fleet/legalDocuments";

const FILE = path.resolve(
	__dirname,
	"../msp/fleet/legal/enterprise-licence.txt",
);
// The approved wording. A new hash needs a new approval of the text.
const APPROVED =
	"4f7fdad1b9167610d3d79ab35567d346b61e1f81d056708126da714cfefc12c1";

it("carries the approved Enterprise Licence, byte for byte", async () => {
	const file = fs.readFileSync(FILE);
	expect(createHash("sha256").update(file).digest("hex")).toBe(APPROVED);
	expect(await ENTERPRISE_LICENCE.load()).toBe(file.toString("utf8"));
});
