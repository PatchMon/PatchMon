import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import HostInfoCard from "../../components/host/HostInfoCard";
import CutText, { ONE_LINE } from "../../components/ui/CutText";

const NAME = "web-01.production.internal.example.com";

afterEach(() => vi.restoreAllMocks());

it("leaves a text that fits alone", () => {
	render(<CutText text={NAME} />);
	expect(screen.getByText(NAME)).toBeInTheDocument();
	expect(screen.queryByRole("button")).toBeNull();
});

it("shows all of a cut text on focus and on a tap", async () => {
	vi.spyOn(Element.prototype, "scrollHeight", "get").mockReturnValue(60);
	vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(40);
	render(<CutText text={NAME} />);
	const button = screen.getByRole("button", { name: NAME });
	act(() => button.focus());
	expect(await screen.findByRole("tooltip")).toHaveTextContent(NAME);
	act(() => button.blur());
	expect(screen.queryByRole("tooltip")).toBeNull();
	fireEvent.click(button);
	expect(await screen.findByRole("tooltip")).toHaveTextContent(NAME);
});

it("keeps every value of Host information on one line, and readable in full", async () => {
	vi.spyOn(Element.prototype, "scrollWidth", "get").mockReturnValue(400);
	vi.spyOn(Element.prototype, "clientWidth", "get").mockReturnValue(160);
	render(
		<HostInfoCard
			host={{
				friendly_name: "Production database primary, London DC2",
				hostname: NAME,
				os_type: "Red Hat Enterprise Linux",
				os_version: "9.8 (Plow) Extended Update Support",
				ip: "2001:db8:85a3:8d3:1319:8a2e:370:7348",
			}}
		/>,
	);
	for (const text of [
		"Production database primary, London DC2",
		NAME,
		"Red Hat Enterprise Linux 9.8 (Plow) Extended Update Support",
		"2001:db8:85a3:8d3:1319:8a2e:370:7348",
	]) {
		expect(screen.getByText(text)).toHaveClass(...ONE_LINE.split(" "));
		const button = screen.getByRole("button", { name: text });
		act(() => button.focus());
		expect(await screen.findByRole("tooltip")).toHaveTextContent(text);
		act(() => button.blur());
	}
});
