import { act, fireEvent, render, screen } from "@testing-library/react";
import { useRef } from "react";
import { Link, MemoryRouter, useNavigate } from "react-router-dom";
import { beforeEach, expect, it, vi } from "vitest";
import { usePhoneSection } from "../../hooks/usePhoneSection";

let navigate;
const scroll = vi.fn();
const Page = ({ section }) => {
	const ref = useRef(null);
	navigate = useNavigate();
	usePhoneSection(section, ref);
	return (
		<div
			ref={(el) => {
				if (el) el.scrollIntoView = scroll;
				ref.current = el;
			}}
		>
			<Link to="?tab=activity&type=reboot">Reboot history</Link>
		</div>
	);
};
const page = (section) => (
	<MemoryRouter initialEntries={["/hosts/h1"]}>
		<Page section={section} />
	</MemoryRouter>
);

beforeEach(() => scroll.mockClear());

it("scrolls to the section, again for the same link, and not for a filter", async () => {
	const { rerender } = render(page(null));
	expect(scroll).not.toHaveBeenCalled();
	rerender(page("activity"));
	expect(scroll).toHaveBeenCalledTimes(1);
	const follow = () => fireEvent.click(screen.getByText("Reboot history"));
	follow();
	expect(scroll).toHaveBeenCalledTimes(2);
	follow();
	expect(scroll).toHaveBeenCalledTimes(3);
	await act(async () => navigate("?tab=activity&q=x", { replace: true }));
	expect(scroll).toHaveBeenCalledTimes(3);
	follow();
	expect(scroll).toHaveBeenCalledTimes(4);
	rerender(page("policy"));
	expect(scroll).toHaveBeenCalledTimes(5);
});
