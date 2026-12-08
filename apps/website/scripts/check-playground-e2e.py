#!/usr/bin/env python3
"""End-to-end Playwright verification for the editable playground on the built site.

Serves apps/website/dist/client over localhost HTTP and verifies:
1. Editing a YAML value in vars.yaml and pressing Run reloads the WebAssembly example with the change.
2. A YAML error shows file, line, and fix inline while leaving the last good run active in place.
3. A share link reproduces the edited files on a fresh page load and runs with them.

Usage:
  python3 apps/website/scripts/check-playground-e2e.py [--browsers chrome,webkit] [--screenshots DIR]
"""

from __future__ import annotations

import argparse
import functools
import http.server
import pathlib
import sys
import threading
from playwright.sync_api import sync_playwright


class QuietStaticHandler(http.server.SimpleHTTPRequestHandler):
    extensions_map = {
        **http.server.SimpleHTTPRequestHandler.extensions_map,
        ".wasm": "application/wasm",
        ".js": "application/javascript",
        ".mjs": "application/javascript",
        ".css": "text/css",
        ".json": "application/json",
        ".svg": "image/svg+xml",
        ".webmanifest": "application/manifest+json",
    }

    def log_message(self, format: str, *args: object) -> None:  # noqa: A002
        return

    def copyfile(self, source, outputfile) -> None:
        try:
            super().copyfile(source, outputfile)
        except (BrokenPipeError, ConnectionResetError):
            pass


def start_static_server(dist_dir: pathlib.Path) -> tuple[http.server.ThreadingHTTPServer, int]:
    handler = functools.partial(QuietStaticHandler, directory=str(dist_dir))
    server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
    server.daemon_threads = True
    port = server.server_address[1]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    return server, port


def run_browser_suite(playwright, browser_name: str, base_url: str, screenshots_dir: pathlib.Path | None) -> None:
    if browser_name == "chrome":
        browser = playwright.chromium.launch(channel="chrome", headless=True)
    elif browser_name == "chromium":
        browser = playwright.chromium.launch(headless=True)
    elif browser_name == "webkit":
        browser = playwright.webkit.launch(headless=True)
    else:
        raise ValueError(f"unsupported browser: {browser_name}")

    try:
        context = browser.new_context(viewport={"width": 1440, "height": 900}, locale="en-US")
        page = context.new_page()
        page_errors: list[str] = []
        page.on("pageerror", lambda err: page_errors.append(str(err)))

        url = f"{base_url}/playground/slidegem/"
        page.goto(url, wait_until="load")

        editor = page.locator('[data-testid="playground-editor"]')
        editor.wait_for(state="visible", timeout=15_000)
        initial_yaml = editor.input_value()
        assert "initial_moves" in initial_yaml and "default: 25" in initial_yaml, (
            f"[{browser_name}] expected default vars.yaml with initial_moves=25"
        )

        # 1. Start the example with default YAML.
        page.locator('[data-testid="playground-run"]').click()
        stage = page.locator(".playground__stage")
        page.wait_for_function(
            "() => document.querySelector('.playground__stage')?.getAttribute('data-run') === '1'",
            timeout=10_000,
        )
        frame = page.frame_locator("iframe.playground__frame")
        # Wait for Go WASM to boot and report status + render HUD with 25 moves.
        page.wait_for_function(
            """() => {
                const f = document.querySelector('iframe.playground__frame');
                return Boolean(f && f.contentWindow && f.contentWindow.__nsgoPlaygroundStatus);
            }""",
            timeout=60_000,
        )
        status1 = page.evaluate("() => document.querySelector('iframe.playground__frame').contentWindow.__nsgoPlaygroundStatus")
        assert status1["example"] == "slidegem", f"[{browser_name}] unexpected status1: {status1}"
        assert status1.get("error") is None, f"[{browser_name}] unexpected error in status1: {status1}"
        frame.get_by_text("25", exact=True).wait_for(state="visible", timeout=30_000)

        # 2. Edit vars.yaml (initial_moves: 25 -> 42) and press Apply & Run.
        edited_yaml = initial_yaml.replace("default: 25", "default: 42", 1)
        assert edited_yaml != initial_yaml
        editor.fill(edited_yaml)
        page.locator('[data-testid="playground-run"]').click()

        page.wait_for_function(
            "() => document.querySelector('.playground__stage')?.getAttribute('data-run') === '2'",
            timeout=10_000,
        )
        page.wait_for_function(
            """() => {
                const f = document.querySelector('iframe.playground__frame');
                const st = f && f.contentWindow && f.contentWindow.__nsgoPlaygroundStatus;
                return Boolean(st && Array.isArray(st.applied) && st.applied.includes('vars.yaml'));
            }""",
            timeout=60_000,
        )
        status2 = page.evaluate("() => document.querySelector('iframe.playground__frame').contentWindow.__nsgoPlaygroundStatus")
        assert status2.get("error") is None, f"[{browser_name}] unexpected error in status2: {status2}"
        assert "vars.yaml" in status2.get("applied", []), f"[{browser_name}] vars.yaml not applied: {status2}"
        frame.get_by_text("42", exact=True).wait_for(state="visible", timeout=30_000)

        if screenshots_dir is not None and browser_name == "chrome":
            screenshots_dir.mkdir(parents=True, exist_ok=True)
            page.evaluate(
                """() => {
                    const ta = document.querySelector('[data-testid="playground-editor"]');
                    if (ta) { ta.scrollTop = 0; ta.dispatchEvent(new Event('scroll')); }
                }"""
            )
            page.screenshot(path=str(screenshots_dir / "after-slidegem-edited.png"))

        # 3. Introduce a YAML error (out-of-range default: 999 > max: 99) and press Run.
        # Verify inline error shows file, line, and fix, and last good run (run=2, 42 moves) stays in place!
        broken_yaml = edited_yaml.replace("default: 42", "default: 999", 1)
        editor.fill(broken_yaml)
        page.locator('[data-testid="playground-run"]').click()

        err_box = page.locator('[data-testid="playground-errors"]')
        err_box.wait_for(state="visible", timeout=5_000)
        err_text = err_box.inner_text()
        assert "vars.yaml:5" in err_text, f"[{browser_name}] expected vars.yaml:5 in error text, got: {err_text}"
        assert "fix:" in err_text, f"[{browser_name}] expected fix hint in error text, got: {err_text}"
        assert stage.get_attribute("data-run") == "2", f"[{browser_name}] run key changed on YAML error!"
        # Confirm the running iframe is untouched and still displays 42 moves.
        assert frame.get_by_text("42", exact=True).is_visible(), f"[{browser_name}] last good run disappeared!"

        if screenshots_dir is not None and browser_name == "chrome":
            page.screenshot(path=str(screenshots_dir / "after-slidegem-error.png"))

        # 4. Restore valid edited YAML, click Share link, open in a fresh browser context, verify reproduction.
        editor.fill(edited_yaml)
        page.locator('[data-testid="playground-share"]').click()
        page.wait_for_function("() => window.location.hash.includes('edit=v1.')", timeout=5_000)
        share_url = page.url
        assert "#file=vars.yaml&edit=v1." in share_url or "edit=v1." in share_url, (
            f"[{browser_name}] unexpected share URL: {share_url}"
        )

        fresh_ctx = browser.new_context(viewport={"width": 1440, "height": 900}, locale="en-US")
        try:
            fresh_page = fresh_ctx.new_page()
            fresh_page.goto(share_url, wait_until="load")
            fresh_editor = fresh_page.locator('[data-testid="playground-editor"]')
            fresh_editor.wait_for(state="visible", timeout=15_000)
            fresh_page.wait_for_function(
                "() => document.querySelector('[data-testid=\"playground-editor\"]')?.value.includes('default: 42')",
                timeout=10_000,
            )
            fresh_page.locator('[data-testid="playground-run"]').click()
            fresh_page.wait_for_function(
                """() => {
                    const f = document.querySelector('iframe.playground__frame');
                    const st = f && f.contentWindow && f.contentWindow.__nsgoPlaygroundStatus;
                    return Boolean(st && Array.isArray(st.applied) && st.applied.includes('vars.yaml'));
                }""",
                timeout=60_000,
            )
            fresh_frame = fresh_page.frame_locator("iframe.playground__frame")
            fresh_frame.get_by_text("42", exact=True).wait_for(state="visible", timeout=30_000)
        finally:
            fresh_ctx.close()

        assert not page_errors, f"[{browser_name}] uncaught page errors: {page_errors}"
        print(f"PASS [{browser_name}]: edit+reload, inline loaderr preserving last good run, and share link verified", flush=True)
    finally:
        browser.close()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--dist", default=str(pathlib.Path(__file__).resolve().parents[1] / "dist" / "client"))
    parser.add_argument("--browsers", default="chrome")
    parser.add_argument("--screenshots", default="")
    args = parser.parse_args()

    dist_dir = pathlib.Path(args.dist)
    if not (dist_dir / "playground" / "slidegem" / "index.html").exists():
        print(f"error: built site missing at {dist_dir}; run `bun run --cwd apps/website build` first", file=sys.stderr)
        return 1

    server, port = start_static_server(dist_dir)
    base_url = f"http://127.0.0.1:{port}"
    screenshots_dir = pathlib.Path(args.screenshots) if args.screenshots else None
    browsers = [b.strip() for b in args.browsers.split(",") if b.strip()]

    try:
        with sync_playwright() as p:
            for b in browsers:
                run_browser_suite(p, b, base_url, screenshots_dir)
    finally:
        server.shutdown()
        server.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
