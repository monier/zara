import { randomUUID } from "node:crypto";
import * as allure from "allure-js-commons";
import { query } from "../../helpers/db";
import { ApiViewer, b64url, openSse, openViewerStream, shareRow } from "../../helpers/sharing";
import { apiOwner, randomPayload } from "../../helpers/vaults";
import { expect, test } from "../../fixtures/test";

// @api: the server's own sharing rules — what an unknown, expired or wrong vault looks like, the
// attempt answers, the viewer session and its limits, and the live streams across instances. API
// owners choose their share material, so the "right password" is the verifier they stored.

const PEER_URL = process.env.E2E_PEER_URL ?? "http://api-peer:8080";

/** An API owner with a vault whose tag and verifier the test knows. */
async function sharedVault(
  browser: Parameters<typeof apiOwner>[0],
  newApi: Parameters<typeof apiOwner>[1],
) {
  const owner = await apiOwner(browser, newApi);
  const tag = b64url(16);
  const verifier = b64url(32);
  const vault = await owner.createVault({ tag, verifier });
  return { owner, vault, tag, verifier };
}

/** The body of an answer without what differs per request. */
async function answerOf(response: { status(): number; json(): Promise<unknown> }) {
  return { status: response.status(), body: await response.json() };
}

test.describe("Sharing — server rules and live streams @api", () => {
  test.beforeEach(async () => {
    await allure.epic("Scenarios");
    await allure.feature("Sharing");
  });

  test("14 Unknown, expired and deleted vaults answer alike, and a wrong ID counts against no vault", async ({
    browser,
    newApi,
  }) => {
    const { owner, vault, tag, verifier } = await sharedVault(browser, newApi);
    const viewer = await ApiViewer.create(newApi, tag);
    await viewer.greet();
    const unknown = new ApiViewer(viewer.api, b64url(16));
    unknown.viewerCookie = viewer.viewerCookie;

    const unknownHello = await answerOf(await unknown.hello());
    const unknownUnlock = await answerOf(await unknown.unlock(verifier));
    const unknownRead = await answerOf(await unknown.read());
    expect(unknownHello).toEqual({
      status: 404,
      body: {
        status: "Error",
        code: "NOT_FOUND",
        message: "This link isn't available.",
        data: null,
      },
    });
    expect((await shareRow(vault.id)).failed_total).toBe(0);
    expect(
      await query("SELECT 1 FROM viewer_attempts WHERE vault_id = $1", [vault.id]),
    ).toHaveLength(0);

    await query("UPDATE vaults SET expires_at = now() - interval '1 second' WHERE id = $1", [
      vault.id,
    ]);
    expect(await answerOf(await viewer.hello())).toEqual(unknownHello);
    expect(await answerOf(await viewer.unlock(verifier))).toEqual(unknownUnlock);
    expect(await answerOf(await viewer.read())).toEqual(unknownRead);

    const second = await owner.createVault({ tag: b64url(16) });
    const deleted = new ApiViewer(
      viewer.api,
      (
        await query<{ tag: Buffer }>("SELECT tag FROM vaults WHERE id = $1", [second.id])
      )[0].tag.toString("base64url"),
    );
    deleted.viewerCookie = viewer.viewerCookie;
    expect((await owner.call("DELETE", `/api/v1/vaults/${second.id}`)).status()).toBe(200);
    expect(await answerOf(await deleted.hello())).toEqual(unknownHello);
  });

  test("15 The right password with a wrong ID cannot succeed; wrong epoch and malformed verifier are a wrong password", async ({
    browser,
    newApi,
  }) => {
    const a = await sharedVault(browser, newApi);
    const b = await sharedVault(browser, newApi);
    await test.step("A's verifier on an unknown tag: unavailable", async () => {
      const viewer = await ApiViewer.create(newApi, b64url(16));
      expect((await viewer.hello()).status()).toBe(404);
      expect((await viewer.unlock(a.verifier)).status()).toBe(404);
    });
    await test.step("A's verifier on B's tag: a counted wrong password", async () => {
      const viewer = await ApiViewer.create(newApi, b.tag);
      await viewer.greet();
      const response = await viewer.unlock(a.verifier);
      expect(response.status()).toBe(401);
      expect((await response.json()).code).toBe("WRONG_PASSWORD");
      expect((await shareRow(b.vault.id)).failed_total).toBe(1);
    });
    const answers: unknown[] = [];
    for (const [label, verifier, epoch] of [
      ["random verifier", b64url(32), 1],
      ["right verifier, wrong epoch", a.verifier, 2],
      ["malformed verifier", "not*base64", 1],
      ["short verifier", b64url(8), 1],
    ] as const) {
      await test.step(label, async () => {
        const viewer = await ApiViewer.create(newApi, a.tag);
        await viewer.greet();
        const response = await viewer.unlock(verifier, epoch);
        const body = await response.json();
        expect(response.status()).toBe(401);
        answers.push({
          code: body.code,
          message: body.message,
          attemptsLeft: body.data.attemptsLeft,
          retryInSeconds: body.data.retryInSeconds > 25,
        });
      });
    }
    expect(new Set(answers.map((x) => JSON.stringify(x))).size, "indistinguishable answers").toBe(
      1,
    );
    expect((await shareRow(a.vault.id)).failed_total).toBe(4);
  });

  test("16 Every owner route refuses a viewer session, and the viewer surface has no write route", async ({
    browser,
    newApi,
  }) => {
    const { owner, vault, tag, verifier } = await sharedVault(browser, newApi);
    const item = await owner.addItem(vault.id);
    const viewer = await ApiViewer.create(newApi, tag);
    await viewer.greet();
    expect((await viewer.unlock(verifier)).status()).toBe(200);
    const cookie = [viewer.viewerCookie, viewer.sessionCookie].join("; ");
    const routes: [string, string, unknown?][] = [
      ["GET", "/api/v1/vaults"],
      ["GET", `/api/v1/vaults/${vault.id}`],
      [
        "PUT",
        `/api/v1/vaults/${vault.id}`,
        { encName: randomPayload(40), expiresAt: new Date(Date.now() + 3_600_000).toISOString() },
      ],
      ["DELETE", `/api/v1/vaults/${vault.id}`],
      [
        "POST",
        `/api/v1/vaults/${vault.id}/items`,
        { id: randomUUID(), type: "text", encPayload: randomPayload(40) },
      ],
      [
        "PUT",
        `/api/v1/vaults/${vault.id}/items/${item.id}`,
        { baseRev: 1, encPayload: randomPayload(40) },
      ],
      ["DELETE", `/api/v1/vaults/${vault.id}/items/${item.id}`],
      ["PUT", `/api/v1/vaults/${vault.id}/items/order`, { itemIds: [item.id] }],
      [
        "POST",
        `/api/v1/vaults/${vault.id}/rotate`,
        {
          pwEpoch: 1,
          shareSalt: b64url(16),
          verifier: b64url(32),
          wrappedVkShare: b64url(60),
          encPassword: b64url(34),
        },
      ],
      ["POST", `/api/v1/vaults/${vault.id}/ack`, { kind: "attempts" }],
    ];
    for (const [method, url, data] of routes) {
      const response = await viewer.api.fetch(url, {
        method,
        headers: { Cookie: cookie, "X-Zara-Csrf": "1" },
        data,
      });
      expect(response.status(), `${method} ${url}`).toBe(401);
    }
    for (const method of ["POST", "PUT", "DELETE"]) {
      const response = await viewer.api.fetch(`/api/v1/share/${tag}/items/${item.id}`, {
        method,
        headers: { Cookie: cookie, "X-Zara-Csrf": "1" },
        data: {},
      });
      expect(response.status(), method).toBe(405);
    }
    const read = await viewer.read();
    expect(read.status()).toBe(200);
    expect((await read.json()).data.vault.items).toHaveLength(1);
    expect(
      (await query<{ rev: string }>("SELECT rev FROM vault_items WHERE id = $1", [item.id]))[0].rev,
    ).toBe("1");
  });

  test("17 Attempt answers: a wrong password starts the wait, the wait refuses even the right one without counting, the anti-forgery header is required", async ({
    browser,
    newApi,
  }) => {
    const { vault, tag, verifier } = await sharedVault(browser, newApi);
    const viewer = await ApiViewer.create(newApi, tag);
    const greeting = await viewer.greet();
    expect(greeting).toMatchObject({ pwEpoch: 1, attemptsLeft: 3, paused: false });
    const noHeader = await viewer.api.post(`/api/v1/share/${tag}/unlock`, {
      headers: { Cookie: viewer.viewerCookie ?? "" },
      data: { pwEpoch: 1, verifier },
    });
    expect(noHeader.status()).toBe(403);
    const noViewer = await (
      await newApi()
    ).post(`/api/v1/share/${tag}/unlock`, {
      headers: { "X-Zara-Csrf": "1" },
      data: { pwEpoch: 1, verifier },
    });
    expect((await noViewer.json()).code).toBe("VIEWER_REQUIRED");

    const wrong = await viewer.fail();
    const wrongBody = await wrong.json();
    expect(wrong.status()).toBe(401);
    expect(wrongBody.data).toMatchObject({ attemptsLeft: 2, lockedUntil: null });
    expect(wrongBody.data.retryInSeconds).toBeGreaterThanOrEqual(29);
    const waiting = await viewer.unlock(verifier);
    expect(waiting.status()).toBe(429);
    expect((await waiting.json()).code).toBe("SHARE_WAIT");
    expect(viewer.sessionCookie).toBeNull();
    expect((await shareRow(vault.id)).failed_total).toBe(1);
    const again = await viewer.greet();
    expect(again.attemptsLeft).toBe(2);
    expect((again as unknown as { retryInSeconds: number }).retryInSeconds).toBeGreaterThan(20);
  });

  test("18 Live: the viewer stream on another instance gets changes, the owner stream counts viewers and failures, a rotation ends the viewer's session", async ({
    browser,
    newApi,
  }) => {
    const { owner, vault, tag, verifier } = await sharedVault(browser, newApi);
    const viewer = await ApiViewer.create(newApi, tag);
    await viewer.greet();
    expect((await viewer.unlock(verifier)).status()).toBe(200);
    const ownerStream = await openSse(PEER_URL, `/api/v1/vaults/${vault.id}/events`, owner.cookie);
    const viewerStream = await openViewerStream(PEER_URL, viewer);
    try {
      expect(viewerStream.status).toBe(200);
      expect(await viewerStream.waitFor((e) => e.event === "hello")).toBeTruthy();
      const counted = await ownerStream.waitFor(
        (e) => e.event === "viewers.changed" && (e.data.share as { viewers: number }).viewers === 1,
      );
      expect(counted, "the owner sees one viewer").toBeTruthy();

      const item = await owner.addItem(vault.id);
      const upserted = await viewerStream.waitFor((e) => e.event === "item.upserted");
      expect(upserted?.data).toMatchObject({ itemId: item.id, seq: item.seq, vaultId: vault.id });
      expect(JSON.stringify(upserted?.data)).not.toContain("encPayload");
      expect((await viewer.read(`/items/${item.id}`)).status()).toBe(200);

      const guesser = await ApiViewer.create(newApi, tag);
      await guesser.fail();
      const attempts = await ownerStream.waitFor((e) => e.event === "attempts.changed");
      expect(attempts?.data.share).toMatchObject({
        failedTotal: 1,
        failedOnEpoch: 1,
        rotationPending: false,
      });
      expect(viewerStream.events.map((e) => e.event)).not.toContain("attempts.changed");

      const rotated = await owner.call("POST", `/api/v1/vaults/${vault.id}/rotate`, {
        pwEpoch: 1,
        shareSalt: b64url(16),
        verifier: b64url(32),
        wrappedVkShare: b64url(60),
        encPassword: b64url(34),
      });
      expect(rotated.status()).toBe(200);
      expect(await viewerStream.waitFor((e) => e.event === "share.rotated")).toBeTruthy();
      await expect.poll(() => viewerStream.ended).toBe(true);
      expect((await viewer.read()).status()).toBe(401);
      expect(
        await ownerStream.waitFor(
          (e) =>
            e.event === "viewers.changed" && (e.data.share as { viewers: number }).viewers === 0,
        ),
      ).toBeTruthy();
      const stale = await owner.call("POST", `/api/v1/vaults/${vault.id}/rotate`, {
        pwEpoch: 1,
        shareSalt: b64url(16),
        verifier: b64url(32),
        wrappedVkShare: b64url(60),
        encPassword: b64url(34),
      });
      expect(stale.status()).toBe(409);
      expect((await stale.json()).code).toBe("ROTATION_CONFLICT");
    } finally {
      await ownerStream.close();
      await viewerStream.close();
    }
  });

  test("19 A viewer session and the counters live in the database: another instance honours them", async ({
    browser,
    newApi,
  }) => {
    const { vault, tag, verifier } = await sharedVault(browser, newApi);
    const viewer = await ApiViewer.create(newApi, tag);
    await viewer.greet();
    await viewer.fail();
    const peer = new ApiViewer(await newApi({ baseURL: PEER_URL }), tag);
    peer.viewerCookie = viewer.viewerCookie;
    const waiting = await peer.unlock(verifier);
    expect(waiting.status(), "the 30-second wait holds on another instance").toBe(429);
    await query(
      "UPDATE viewer_attempts SET attempted_at = attempted_at - interval '31 seconds' WHERE vault_id = $1",
      [vault.id],
    );
    expect((await peer.unlock(verifier)).status()).toBe(200);
    viewer.sessionCookie = peer.sessionCookie;
    const read = await viewer.read();
    expect(read.status(), "the session opened on one instance reads on another").toBe(200);
  });
});
