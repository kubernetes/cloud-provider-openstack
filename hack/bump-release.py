#!/usr/bin/env python3

# Copyright 2026 The Kubernetes Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

# /// script
# requires-python = ">=3.11"
# dependencies = [
#   "rich",
#   "ruamel.yaml",
# ]
# ///
#
# Dependencies are resolved automatically via the PEP 723 metadata above.
# Run with uv:
#   uv run hack/bump-release.py
#   uv run hack/bump-release.py [--task pre-release|post-release]
#
# Or with pipx:
#   pipx run hack/bump-release.py
#   pipx run hack/bump-release.py [--task pre-release|post-release]

import argparse
import re
import subprocess
import sys
from pathlib import Path

from rich.console import Console
from rich.prompt import Confirm
from ruamel.yaml import YAML

console = Console()

CHART_FILES = sorted(Path("charts").glob("*/Chart.yaml"))
RELEASE_DIRS = [Path("docs"), Path("manifests"), Path("examples")]
TEXT_SUFFIXES = {".yaml", ".yml", ".md", ".sh", ".json", ".txt", ".conf"}

APP_VERSION_RE = re.compile(r"^v(?P<major>\d+)\.(?P<x>\d+)\.(?P<y>\d+)$")
VERSION_RE = re.compile(r"^(?P<major>\d+)\.(?P<x>\d+)\.(?P<z>\d+)$")
VERSION_MASTER_RE = re.compile(r"^(?P<major>\d+)\.(?P<x>\d+)\.0-dev$")


def git(*args: str) -> str:
    return subprocess.run(
        ["git", *args], capture_output=True, text=True, check=True
    ).stdout.strip()


def git_check(*args: str) -> bool:
    return (
        subprocess.run(
            ["git", *args], capture_output=True, check=False
        ).returncode
        == 0
    )


def find_base_branch() -> str | None:
    """Return 'master' or a 'release-N.N' name for the closest ancestor of HEAD.

    Checks all remotes so the result is not tied to a specific remote name.
    """
    # Build a map of logical branch name -> remote refs across all remotes.
    # A logical branch (e.g. "release-1.36") may exist on several remotes.
    candidates: dict[str, list[str]] = {}
    for ref in git(
        "for-each-ref", "--format=%(refname:short)", "refs/remotes/"
    ).splitlines():
        if ref.endswith("/HEAD"):
            continue
        logical = ref.split("/", 1)[-1]
        if logical == "master" or re.fullmatch(r"release-\d+\.\d+", logical):
            candidates.setdefault(logical, []).append(ref)

    best_name: str | None = None
    best_merge_base: str | None = None

    for logical_name, refs in candidates.items():
        for full_ref in refs:
            try:
                mb = git("merge-base", "HEAD", full_ref)
            except subprocess.CalledProcessError:
                continue
            if best_merge_base is None or git_check(
                "merge-base", "--is-ancestor", best_merge_base, mb
            ):
                best_name, best_merge_base = logical_name, mb

    return best_name


def find_last_cpo_tag() -> str:
    """Return the most recent vX.Y.Z CPO tag reachable from HEAD."""
    try:
        return git(
            "describe",
            "--tags",
            "--abbrev=0",
            "--match",
            "v[0-9]*.[0-9]*.[0-9]*",
        )
    except subprocess.CalledProcessError:
        sys.exit(
            "ERROR: No CPO release tag (vX.Y.Z) found reachable from HEAD."
        )


def find_last_chart_tag(chart_name: str) -> str | None:
    """Return the most recent release tag for a chart, or None if none exists."""
    try:
        return git(
            "describe",
            "--tags",
            "--abbrev=0",
            "--match",
            f"{chart_name}-[0-9]*.[0-9]*.[0-9]*",
        )
    except subprocess.CalledProcessError:
        return None


def load_chart(path: Path) -> tuple[YAML, dict]:
    yaml = YAML()
    yaml.preserve_quotes = True
    # Do not wrap icon URL line
    yaml.width = 110
    with path.open() as f:
        return yaml, yaml.load(f)


def read_app_version() -> str:
    """Return appVersion, validating all charts agree on it."""
    _, ref = load_chart(CHART_FILES[0])
    app_version = ref["appVersion"]

    for path in CHART_FILES[1:]:
        _, data = load_chart(path)
        if data["appVersion"] != app_version:
            sys.exit(
                f"ERROR: {path} has a different appVersion from {CHART_FILES[0]}:\n"
                f"  {data['appVersion']!r} vs {app_version!r}"
            )

    return app_version


def update_chart(path: Path, new_app_version: str, new_version: str) -> None:
    yaml, data = load_chart(path)
    data["appVersion"] = new_app_version
    data["version"] = new_version
    with path.open("w") as f:
        yaml.dump(data, f)


def update_files(old_version: str, new_version: str) -> None:
    """Replace old_version with new_version in all text files under RELEASE_DIRS."""
    for directory in RELEASE_DIRS:
        for path in sorted(directory.rglob("*")):
            if not path.is_file() or path.suffix not in TEXT_SUFFIXES:
                continue
            text = path.read_text()
            if old_version in text:
                path.write_text(text.replace(old_version, new_version))
                console.print(f"  Updated [dim]{path}[/dim]")


def release_master_pre() -> None:
    app_version = read_app_version()

    m_app = APP_VERSION_RE.match(app_version)
    if not m_app:
        sys.exit(
            f"ERROR: Expected appVersion to match 'v1.X.Y', got: {app_version!r}"
        )

    app_x = int(m_app.group("x"))

    # Inspect first chart to determine target version and workflow state
    _, ref_data = load_chart(CHART_FILES[0])
    ref_chart_version = ref_data["version"]

    m_ver = VERSION_MASTER_RE.match(ref_chart_version)
    if not m_ver:
        if VERSION_RE.match(ref_chart_version):
            sys.exit(
                f"ERROR: {CHART_FILES[0].parent.name}: chart version is {ref_chart_version!r} "
                "(no -dev suffix). Did you already prepare the release, or do you need to "
                "run the post-release task first?"
            )
        sys.exit(
            f"ERROR: {CHART_FILES[0].parent.name}: expected 'MAJOR.X.0-dev', "
            f"got: {ref_chart_version!r}"
        )

    chart_x = int(m_ver.group("x"))

    # In the post-release workflow, appVersion and image tags were already bumped
    # to the upcoming version (i.e. app_x == chart_x).
    # In the legacy workflow, appVersion was at the previous release (chart_x == app_x + 1).
    if chart_x == app_x:
        target_tag = f"1.{app_x}.0"
        new_app_version = app_version
        update_images = False
    elif chart_x == app_x + 1:
        target_tag = f"1.{chart_x}.0"
        new_app_version = f"v{target_tag}"
        update_images = True
    else:
        sys.exit(
            f"ERROR: Minor version mismatch between appVersion ({app_version}) and "
            f"chart version ({ref_chart_version})"
        )

    console.print(
        "[dim]Pre-release task: Preparing Helm charts for Kubernetes major version "
        f"([bold]{target_tag}[/bold]) release by removing the -dev suffix.[/dim]"
    )
    console.print()
    if not Confirm.ask(
        f"Prepare Helm charts for release {target_tag}?", default=False
    ):
        print("Exiting.")
        sys.exit(0)
    print()

    print(f"Preparing release {target_tag}")
    for path in CHART_FILES:
        _, data = load_chart(path)
        current_version = data["version"]

        m_v = VERSION_MASTER_RE.match(current_version)
        if not m_v:
            sys.exit(
                f"ERROR: {path.parent.name}: expected 'MAJOR.{chart_x}.0-dev', "
                f"got: {current_version!r}"
            )
        if int(m_v.group("x")) != chart_x:
            sys.exit(
                f"ERROR: {path.parent.name}: expected version minor {chart_x}, "
                f"got: {current_version!r}"
            )

        new_version = f"{m_v.group('major')}.{chart_x}.0"
        print(
            f"  {path.parent.name}: version {current_version} -> {new_version}"
        )
        update_chart(path, new_app_version, new_version)

    if update_images:
        print("Updating image references:")
        update_files(app_version, new_app_version)
    else:
        print(
            f"Image references and appVersion are already at {new_app_version}."
        )


def release_master_post() -> None:
    app_version = read_app_version()

    m_app = APP_VERSION_RE.match(app_version)
    if not m_app:
        sys.exit(
            f"ERROR: Expected appVersion to match 'v1.X.Y', got: {app_version!r}"
        )

    app_x = int(m_app.group("x"))

    # Validate chart versions and determine if already bumped
    for path in CHART_FILES:
        _, data = load_chart(path)
        current_version = data["version"]

        m_dev = VERSION_MASTER_RE.match(current_version)
        if m_dev:
            if int(m_dev.group("x")) == app_x:
                console.print(
                    f"[yellow]Charts and image references are already bumped to {app_version} "
                    f"({current_version}). Nothing to do.[/yellow]"
                )
                return
            sys.exit(
                f"ERROR: {path.parent.name}: unexpected -dev version {current_version!r}. "
                "Post-release task expects a released chart version (e.g. 'MAJOR.X.0')."
            )

        m_ver = VERSION_RE.match(current_version)
        if not m_ver:
            sys.exit(
                f"ERROR: {path.parent.name}: expected version 'MAJOR.X.0' (no -dev suffix), "
                f"got: {current_version!r}"
            )
        if int(m_ver.group("x")) != app_x:
            sys.exit(
                f"ERROR: {path.parent.name}: chart minor {m_ver.group('x')} does not match "
                f"appVersion minor {app_x} ({app_version})"
            )

    next_x = app_x + 1
    next_tag = f"1.{next_x}.0"
    new_app_version = f"v{next_tag}"

    console.print(
        "[dim]Post-release task: Bumping Helm chart versions, appVersion, and all image "
        f"references for the next Kubernetes development cycle ([bold]{next_tag}[/bold]).[/dim]"
    )
    console.print()
    if not Confirm.ask(
        f"Bump image tags and chart versions to {next_tag}?", default=False
    ):
        print("Exiting.")
        sys.exit(0)
    print()

    print(f"Bumping to next development version ({next_tag}):")
    print(f"  appVersion: {app_version} -> {new_app_version}")

    for path in CHART_FILES:
        _, data = load_chart(path)
        current_version = data["version"]
        m_ver = VERSION_RE.match(current_version)
        new_version = f"{m_ver.group('major')}.{next_x}.0-dev"
        print(
            f"  {path.parent.name}: version {current_version} -> {new_version}"
        )
        update_chart(path, new_app_version, new_version)

    print("Updating image references:")
    update_files(app_version, new_app_version)


def detect_master_task() -> str:
    """Auto-detect pre-release or post-release based on chart versions."""
    _, ref_data = load_chart(CHART_FILES[0])
    ref_version = ref_data["version"]

    if VERSION_MASTER_RE.match(ref_version):
        return "pre-release"
    elif VERSION_RE.match(ref_version):
        return "post-release"
    else:
        sys.exit(
            f"ERROR: Cannot auto-detect task: {CHART_FILES[0].parent.name} has "
            f"unexpected version {ref_version!r}. Use --task to specify manually."
        )


def release_master(task: str) -> None:
    if task == "pre-release":
        release_master_pre()
    elif task == "post-release":
        release_master_post()


def changed_files(merge_base: str) -> list[str]:
    return git("diff", "--name-only", merge_base, "HEAD").splitlines()


def release_stable_full(base_branch: str, *, force: bool = False) -> None:
    """Full CPO release: bump appVersion, chart versions, and image references."""
    app_version = read_app_version()

    m_app = APP_VERSION_RE.match(app_version)
    if not m_app:
        sys.exit(
            f"ERROR: Expected appVersion to match 'v1.X.Y', got: {app_version!r}"
        )

    app_x, app_y = int(m_app.group("x")), int(m_app.group("y"))
    new_app_version = f"v{m_app.group('major')}.{app_x}.{app_y + 1}"

    if force:
        reason = "Release forced (automatic change detection bypassed)."
    else:
        reason = "Changes to CPO code detected."

    console.print(
        f"[dim]Detected base branch:[/dim] [bold]{base_branch}[/bold]"
    )
    console.print(
        f"[dim]{reason}. Continuing will release a new CPO patch version "
        f"([bold]{new_app_version}[/bold]) and bump all Helm chart versions.[/dim]"
    )
    console.print()
    if not Confirm.ask(f"Release CPO {new_app_version}?", default=False):
        print("Exiting.")
        sys.exit(0)
    print()

    print("Bumping versions:")
    print(f"  appVersion: {app_version} -> {new_app_version}")

    for path in CHART_FILES:
        _, data = load_chart(path)
        current_version = data["version"]

        m_ver = VERSION_RE.match(current_version)
        if not m_ver:
            sys.exit(
                f"ERROR: {path.parent.name}: expected version 'MAJOR.X.Z' (no -dev suffix), "
                f"got: {current_version!r}"
            )
        if int(m_ver.group("x")) != app_x:
            sys.exit(
                f"ERROR: {path.parent.name}: minor version mismatch with "
                f"appVersion ({app_version}): {current_version!r}"
            )

        new_version = (
            f"{m_ver.group('major')}.{app_x}.{int(m_ver.group('z')) + 1}"
        )
        print(
            f"  {path.parent.name}: version {current_version} -> {new_version}"
        )
        update_chart(path, new_app_version, new_version)

    print("Updating image references:")
    update_files(app_version, new_app_version)


def release_stable_chart_only(base_branch: str, affected: list[Path]) -> None:
    """Chart-only release: bump chart versions without touching appVersion or manifests."""
    app_version = read_app_version()

    m_app = APP_VERSION_RE.match(app_version)
    if not m_app:
        sys.exit(
            f"ERROR: Expected appVersion to match 'v1.X.Y', got: {app_version!r}"
        )

    app_x = int(m_app.group("x"))

    console.print(
        f"[dim]Detected base branch:[/dim] [bold]{base_branch}[/bold]"
    )
    console.print(
        "[dim]No changes to CPO code detected. Continuing will bump only the Helm chart "
        "versions for changed charts (appVersion and image references will not change).[/dim]"
    )
    console.print()
    if not Confirm.ask("Release chart-only update?", default=False):
        print("Exiting.")
        sys.exit(0)
    print()

    print("Bumping chart versions:")

    for path in affected:
        _, data = load_chart(path)
        current_version = data["version"]

        m_ver = VERSION_RE.match(current_version)
        if not m_ver:
            sys.exit(
                f"ERROR: {path.parent.name}: expected version 'MAJOR.X.Z' (no -dev suffix), "
                f"got: {current_version!r}"
            )
        if int(m_ver.group("x")) != app_x:
            sys.exit(
                f"ERROR: {path.parent.name}: minor version mismatch with "
                f"appVersion ({app_version}): {current_version!r}"
            )

        new_version = (
            f"{m_ver.group('major')}.{app_x}.{int(m_ver.group('z')) + 1}"
        )
        print(
            f"  {path.parent.name}: version {current_version} -> {new_version}"
        )
        update_chart(path, app_version, new_version)


def release_stable(base_branch: str, *, force: bool = False) -> None:
    last_cpo_tag = find_last_cpo_tag()
    app_version = read_app_version()

    # If appVersion is already ahead of the last CPO tag, a full release has
    # been prepared but not yet tagged — don't double-bump.
    if app_version != last_cpo_tag:
        console.print(
            f"[yellow]Warning:[/yellow] appVersion is already at {app_version!r} "
            f"(last CPO tag: {last_cpo_tag!r}). "
            f"A CPO release has already been prepared; create the tag to complete it."
        )
        sys.exit(0)

    # Code changes are always measured against the last CPO tag.
    has_code_changes = any(
        f.startswith("cmd/") or f.startswith("pkg/")
        for f in changed_files(last_cpo_tag)
    )

    if has_code_changes:
        release_stable_full(base_branch, force=force)
        return

    # Chart changes are measured against each chart's own last tag so that
    # previously released chart-only changes are not counted again.
    # If a chart's version is already ahead of its last tag, a chart-only
    # release has been prepared but not yet tagged — skip it.
    affected: list[Path] = []
    for chart_path in CHART_FILES:
        chart_name = chart_path.parent.name
        last_chart_tag = find_last_chart_tag(chart_name)
        if last_chart_tag:
            _, data = load_chart(chart_path)
            if data["version"] != last_chart_tag.rsplit("-", 1)[-1]:
                continue
        ref = last_chart_tag if last_chart_tag else last_cpo_tag
        if any(
            f.startswith(f"charts/{chart_name}/") for f in changed_files(ref)
        ):
            affected.append(chart_path)

    if not affected and not force:
        print(
            f"No changes to CPO code or charts detected since {last_cpo_tag}. "
            "Nothing to release."
        )
        sys.exit(0)

    if force and not has_code_changes:
        console.print(
            "[yellow]Warning:[/yellow] --force was specified. "
            "Bypassing automatic change detection."
        )
        release_stable_full(base_branch, force=True)
        return

    release_stable_chart_only(base_branch, affected)


def main() -> None:
    if not CHART_FILES:
        sys.exit(
            "ERROR: No Chart.yaml files found under charts/. Run from the repo root."
        )

    parser = argparse.ArgumentParser(
        description="Bump release versions for cloud-provider-openstack."
    )
    parser.add_argument(
        "--task",
        choices=["pre-release", "post-release"],
        help="Override the auto-detected task on master (pre-release or post-release).",
    )

    parser.add_argument(
        "--force",
        action="store_true",
        help="On a stable branch, bypass change detection and run a full CPO patch release.",
    )

    args = parser.parse_args()
    task = args.task

    base_branch = find_base_branch()

    if base_branch == "master":
        console.print("[dim]Detected base branch:[/dim] [bold]master[/bold]")
        if task:
            console.print(f"[dim]Selected task:[/dim] [bold]{task}[/bold]")
        else:
            task = detect_master_task()
            console.print(f"[dim]Detected task:[/dim] [bold]{task}[/bold]")
        release_master(task)
    elif base_branch is not None:
        release_stable(base_branch, force=args.force)
    else:
        sys.exit(
            "ERROR: Could not determine a base branch.\n"
            "Releases should be made from master or a stable branch (release-X.Y)."
        )

    print("Done.")


if __name__ == "__main__":
    main()
