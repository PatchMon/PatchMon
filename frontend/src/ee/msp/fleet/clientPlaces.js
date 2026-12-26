export const CLIENT_PLACES = [
	{
		key: "shared",
		name: "Shared workspace",
		text: "Best for small clients. You give them host groups, and they see only their own hosts.",
		login:
			"They see their hosts. You choose who may also patch and reboot. Same address for all your clients.",
		note: "They can't bring their own single sign-on.",
		next: "Name the client and choose its host groups, then add users.",
	},
	{
		key: "own_server",
		name: "Own server",
		text: "Best for clients who want their own database. They get a PatchMon of their own, and it shows on your Fleet page.",
		login:
			"Everything their role allows, at their own address, with their own single sign-on if they want it.",
		note: "One more server to run and update.",
		next: "Name the client and copy the join code.",
		needsCode: true,
	},
];
