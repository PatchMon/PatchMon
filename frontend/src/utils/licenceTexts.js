import licence from "../../../LICENSE?url&no-inline";
import notices from "../../../THIRD-PARTY-NOTICES?url&no-inline";

// Only the published source has this file. An import of a missing file would stop the build.
const [enterprise] = Object.values(
	import.meta.glob("../../../LICENSE-ENTERPRIS[E]", {
		query: "?url&no-inline",
		import: "default",
		eager: true,
	}),
);

export const LICENCE_TEXTS = [
	{ label: "PatchMon licence", file: "LICENSE", url: licence },
	{
		label: "PatchMon Enterprise Licence",
		file: "LICENSE-ENTERPRISE",
		url: enterprise,
	},
	{
		label: "Licences of third-party software",
		file: "THIRD-PARTY-NOTICES",
		url: notices,
	},
].filter((text) => text.url);
