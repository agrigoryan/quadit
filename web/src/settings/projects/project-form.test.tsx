// @vitest-environment jsdom
// A project's fields (settings/projects/project-form.tsx): shown to someone
// who may not change the project, none of them can be changed, the colour
// among them, since there is no Save for them to keep it with.

import { render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ProjectFields } from "@/settings/projects/project-form";
import type { FieldErrors } from "@/ui/form";

const errors: FieldErrors = { fields: {}, form: "", fail: () => {}, set: () => {}, clear: () => {} };

it("lets nothing be changed, the colour included, when disabled", () => {
  const set = vi.fn();
  render(
    <ProjectFields
      draft={{ key: "SVA", name: "Savanna", icon: "", color: "#3451e0", description: "" }}
      set={set}
      errors={errors}
      currentKey="SVA"
      disabled
    />,
  );
  expect(screen.getByRole("textbox", { name: "Name" }).hasAttribute("disabled")).toBe(true);
  const colours = screen.getByRole("radiogroup", { name: "Colour" });
  for (const swatch of within(colours).getAllByRole("radio")) expect(swatch.hasAttribute("disabled")).toBe(true);
  expect(screen.getByLabelText("Another colour").hasAttribute("disabled")).toBe(true);
});
