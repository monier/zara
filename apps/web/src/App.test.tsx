import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import App from "./App";

describe("App", () => {
  it("shows the product name as the page heading", () => {
    render(<App />);

    expect(screen.getByRole("heading", { level: 1, name: "Zara" })).toBeInTheDocument();
  });

  it("puts the heading inside the main landmark", () => {
    render(<App />);

    expect(screen.getByRole("main")).toContainElement(screen.getByRole("heading", { level: 1 }));
  });
});
