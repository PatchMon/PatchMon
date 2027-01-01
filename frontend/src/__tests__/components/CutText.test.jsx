import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import CutText from "../../components/ui/CutText";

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
