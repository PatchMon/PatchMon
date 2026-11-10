import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import InstallWarningBanner, {
	installWarningText,
} from "../../components/host/InstallWarningBanner";

const warning =
	"/usr/local/libexec is owned by uid 501, not root; anyone who can write it can replace the agent that runs as root. Fix its ownership or reinstall the agent.";

describe("installWarningText", () => {
	it.each([
		[undefined, ""],
		[{}, ""],
		[{ install_warning: null }, ""],
		[{ install_warning: "   " }, ""],
		[{ install_warning: ` ${warning} ` }, warning],
	])("normalises %j", (host, expected) => {
		expect(installWarningText(host)).toBe(expected);
	});
});

describe("InstallWarningBanner", () => {
	it("renders nothing without a warning", () => {
		const { container } = render(
			<InstallWarningBanner host={{ install_warning: null }} />,
		);
		expect(container).toBeEmptyDOMElement();
	});

	it("renders nothing for an empty warning", () => {
		const { container } = render(
			<InstallWarningBanner host={{ install_warning: "" }} />,
		);
		expect(container).toBeEmptyDOMElement();
	});

	it("shows the heading and the agent's text", () => {
		render(<InstallWarningBanner host={{ install_warning: warning }} />);
		expect(screen.getByRole("alert")).toBeInTheDocument();
		expect(
			screen.getByText("Agent installation is not secure"),
		).toBeInTheDocument();
		expect(screen.getByText(warning)).toBeInTheDocument();
	});
});
