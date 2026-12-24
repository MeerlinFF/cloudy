"""Build the Windows ZIP from the MyGo output, including the licenses of the linked modules."""

import json
import os
import re
import subprocess
from pathlib import Path
from zipfile import ZIP_DEFLATED, ZipFile

BUILD = Path("build/portable")
WINDOWS = BUILD / "windows-amd64"
EXE = WINDOWS / "Cloudy Multi P3.exe"
FOLDER = "Cloudy-Multi-P3/"
LICENSES = {"license", "licence", "unlicense", "copying"}
NOTICES = LICENSES | {"authors", "copyright", "notice", "patents"}


def go(*args):
    return subprocess.check_output(["go", *args], encoding="utf-8").strip()


def packages(tags):
    # go list emits a stream of JSON objects, including each package's effective module.
    stream = go("list", "-deps", "-buildvcs=false", f"-tags={tags}", "-json=Dir,ImportPath,Module,Standard", ".")
    decoder = json.JSONDecoder()
    while stream:
        package, end = decoder.raw_decode(stream)
        yield package
        stream = stream[end:].lstrip()


def module_id(module):
    effective = module.get("Replace", module)
    return effective["Path"] + "@" + effective["Version"]


def notice_files():
    # These sources and assets have no separate entry in the executable's module list.
    yield "github.com/nya-owo/cloudy / AGPL-3.0", Path("LICENSE")
    yield "github.com/egoist/mygo-cloudmusic / AGPL-3.0", Path("LICENSE")
    yield "github.com/chthollyphile/folia-major / AGPL-3.0", Path("LICENSE")
    yield "github.com/marrasen/gunim / internal/beat/LICENSE", Path("internal/beat/LICENSE")
    yield "github.com/mewkiz/flac / internal/flacframe/LICENSE", Path("internal/flacframe/LICENSE")
    yield "github.com/lucide-icons/lucide@92e9f3192b35 / LICENSE", Path("licenses/Lucide.txt")
    yield "Barlow Condensed / OFL", Path("internal/app/support/BarlowCondensed-OFL.txt")
    yield "https://www.unicode.org/license.txt", Path("licenses/Unicode-3.0.txt")

    info = json.loads(go("version", "-m", "-json", str(EXE)))
    settings = {s["Key"]: s["Value"] for s in info["Settings"]}
    required = {module_id(dep) for dep in info["Deps"]}
    required.add(info["GoVersion"])
    goroot = Path(go("env", "GOROOT"))
    seen = set()
    for pkg in packages(settings.get("-tags", "")):
        if pkg.get("Standard"):
            name, root = info["GoVersion"], goroot
        else:
            mod = pkg["Module"]
            if mod.get("Main"):
                continue
            name, root = module_id(mod), Path(mod["Dir"])

        folder = Path(pkg["Dir"])
        if pkg["ImportPath"] == "golang.org/x/net/publicsuffix":
            table = (folder / "table.go").read_text(encoding="utf-8")
            revision = re.search(r"git revision ([a-f0-9]{40})", table)
            if not revision:
                raise ValueError("Unknown Public Suffix List revision")
            url = f"https://github.com/publicsuffix/list/blob/{revision[1]}/public_suffix_list.dat"
            yield url, Path("licenses/MPL-2.0.txt")

        # Some packages carry their own terms below the module root, e.g. MyGo's shader code.
        while folder.is_relative_to(root) and folder not in seen:
            seen.add(folder)
            for path in sorted(folder.iterdir()):
                kind = path.stem.lower()
                if kind not in NOTICES or path.suffix.lower() not in {"", ".txt", ".md", ".rst"}:
                    continue
                if path.is_file():
                    yield f"{name} / {path.relative_to(root).as_posix()}", path
                    if folder == root and kind in LICENSES:
                        required.discard(name)
            if folder == root:
                break
            folder = folder.parent

    if required:
        raise ValueError("Missing licenses: " + ", ".join(sorted(required)))


def notices():
    # Preserve the original texts. List all components sharing identical terms together.
    groups = {}
    for label, path in notice_files():
        if path.is_symlink():
            raise ValueError(path)
        text = path.read_bytes()
        if not text.strip():
            raise ValueError(path)
        groups.setdefault(text, []).append(label)
    sections = []
    for text, labels in groups.items():
        sections.append("\n".join(sorted(labels)).encode("utf-8") + b"\n\n" + text)
    return (b"\n\n" + b"=" * 72 + b"\n\n").join(sections)


def main():
    files = [
        EXE,
        WINDOWS / "icon.png",
        WINDOWS / "fonts/LXGWWenKai-Medium.ttf",
        WINDOWS / "fonts/LXGWWenKai-Regular.ttf",
        WINDOWS / "fonts/OFL.txt",
        Path("LICENSE"),
    ]
    archive = BUILD / os.environ["ZIP"]
    terms = notices()
    with ZipFile(archive, "w", ZIP_DEFLATED) as out:
        for src in files:
            if not src.is_file() or not src.stat().st_size:
                raise FileNotFoundError(src)
            name = src.relative_to(WINDOWS) if src.is_relative_to(WINDOWS) else src
            out.write(src, FOLDER + name.as_posix())
        out.writestr(FOLDER + "THIRD-PARTY-NOTICES.txt", terms)
    with ZipFile(archive) as check:
        bad = check.testzip()
        if bad:
            raise ValueError(bad)


if __name__ == "__main__":
    main()
