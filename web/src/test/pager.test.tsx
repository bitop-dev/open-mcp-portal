import { fireEvent, render, screen } from "@testing-library/react";
import { PagerBar, useCursorPager } from "../components/pager";

const cursors = [undefined, "opaque+one", "opaque/two", "opaque=three"];

function List() {
  const pager = useCursorPager();
  const index = cursors.indexOf(pager.cursor);
  return (
    <>
      <button onClick={pager.reset}>Reset filters</button>
      <output>{pager.cursor ?? "first"}</output>
      <PagerBar pager={pager} pageSize={10} shown={index === 3 ? 2 : 10} nextCursor={cursors[index + 1]} label="Results" />
    </>
  );
}

it("keeps the cursor and range in sync through every five-step navigation sequence", () => {
  render(<List />);
  const next = screen.getByRole("button", { name: "Go to next page" });
  const prev = screen.getByRole("button", { name: "Go to previous page" });
  const reset = screen.getByRole("button", { name: "Reset filters" });

  // Enumerate paths from the first page, including clicks at both boundaries.
  function walk(page: number, remaining: number) {
    expect(screen.getByRole("status")).toHaveTextContent(cursors[page] ?? "first");
    expect(screen.getByText(["1–10", "11–20", "21–30", "31–32"][page]!)).toBeVisible();
    expect(prev.hasAttribute("disabled")).toBe(page === 0);
    expect(next.hasAttribute("disabled")).toBe(page === 3);
    if (!remaining) return;
    for (const [button, target] of [[next, Math.min(3, page + 1)], [prev, Math.max(0, page - 1)], [reset, 0]] as const) {
      fireEvent.click(button);
      walk(target, remaining - 1);
      fireEvent.click(reset);
      for (let i = 0; i < page; i++) fireEvent.click(next);
    }
  }
  walk(0, 5);
});
