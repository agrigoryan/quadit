// @vitest-environment jsdom
// Me → Sign-in and security, connected accounts (settings/me/identities.tsx):
// in a browser each provider not connected has its Connect; in the desktop
// app, which opens a provider's page in the browser where the sign-in its
// window started cannot finish, connecting is sent to the browser instead.

import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { IdentitiesSection } from "@/settings/me/identities";
import { fakeServer } from "@/test/fake-server";
import { WithQuery } from "@/test/query";

beforeEach(() => {
  const server = fakeServer();
  server.get("/api/v1/auth/config", { providers: [{ id: "github", name: "GitHub" }] });
  server.get("/api/v1/auth/identities", { identities: [] });
});

afterEach(() => {
  delete window.quaditDesktop;
  vi.unstubAllGlobals();
});

describe("IdentitiesSection", () => {
  it("offers each provider's Connect in a browser", async () => {
    render(<IdentitiesSection />, { wrapper: WithQuery });
    expect(await screen.findByRole("button", { name: "Connect" })).toBeTruthy();
    expect(screen.queryByText("Connect an account in your browser")).toBeNull();
  });

  it("sends connecting to the browser in the desktop app, on this same page", async () => {
    window.history.replaceState(null, "", "/games/settings/me/security");
    const openInBrowser = vi.fn();
    window.quaditDesktop = { version: "1", notify: () => {}, setBadge: () => {}, openInBrowser };
    render(<IdentitiesSection />, { wrapper: WithQuery });
    await userEvent.click(await screen.findByRole("button", { name: "Open in browser" }));
    expect(openInBrowser).toHaveBeenCalledWith("/games/settings/me/security");
    expect(screen.queryByRole("button", { name: "Connect" })).toBeNull();
  });

  it("says where to connect in a desktop app that cannot open the browser", async () => {
    window.history.replaceState(null, "", "/games/settings/me/security");
    window.quaditDesktop = { version: "1", notify: () => {}, setBadge: () => {} };
    render(<IdentitiesSection />, { wrapper: WithQuery });
    expect(await screen.findByText(/games\/settings\/me\/security in your browser/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Connect" })).toBeNull();
  });
});
