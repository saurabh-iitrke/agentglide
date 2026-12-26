"""Puts each program into a Python package, so that uvx and pip can install it."""
import base64
import hashlib
import sys
import zipfile

version = sys.argv[1]
# The programs need nothing else, so the ones for Linux run on any of them.
systems = {
    "darwin-arm64": "macosx_13_0_arm64",
    "darwin-amd64": "macosx_13_0_x86_64",
    "linux-arm64": "manylinux2014_aarch64.manylinux_2_17_aarch64.musllinux_1_1_aarch64",
    "linux-amd64": "manylinux2014_x86_64.manylinux_2_17_x86_64.musllinux_1_1_x86_64",
}
source = "https://github.com/saurabh-iitrke/agentglide"
metadata = f"""Metadata-Version: 2.4
Name: agentglide
Version: {version}
Summary: Claude Code, Codex and Antigravity in one terminal tab: the right model for each job, a second opinion, and no waiting at a Claude Code usage limit.
Keywords: claude-code,codex,antigravity,gemini,usage-limit,rate-limit,claude-code-usage-limit,codex-usage-limit,handoff,second-opinion,code-review,model-switcher,coding-agent,ai-agents,cli,terminal,modelbaton
License-Expression: MIT
License-File: LICENSE
Project-URL: Homepage, https://agentglide.komiclabs.dev
Project-URL: Source, {source}
Project-URL: Issues, {source}/issues
Classifier: Environment :: Console
Classifier: Intended Audience :: Developers
Classifier: Operating System :: MacOS
Classifier: Operating System :: POSIX :: Linux
Requires-Python: >=3.8
Description-Content-Type: text/markdown

{open("dist/README.md", encoding="utf-8").read()}"""

for system, tag in systems.items():
    info = f"agentglide-{version}.dist-info"
    tags = "".join(f"Tag: py3-none-{t}\n" for t in tag.split("."))
    files = [
        (f"agentglide-{version}.data/scripts/agentglide", open(f"dist/{system}/agentglide", "rb").read(), 0o755),
        (f"{info}/METADATA", metadata.encode(), 0o644),
        (f"{info}/WHEEL", f"Wheel-Version: 1.0\nGenerator: agentglide\nRoot-Is-Purelib: false\n{tags}".encode(), 0o644),
        (f"{info}/licenses/LICENSE", open("LICENSE", "rb").read(), 0o644),
    ]
    record = ""
    with zipfile.ZipFile(f"dist/agentglide-{version}-py3-none-{tag}.whl", "w", zipfile.ZIP_DEFLATED) as wheel:
        for name, data, mode in files + [(f"{info}/RECORD", None, 0o644)]:
            if data is None:
                data = (record + f"{name},,\n").encode()
            else:
                digest = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=").decode()
                record += f"{name},sha256={digest},{len(data)}\n"
            entry = zipfile.ZipInfo(name, (2026, 1, 1, 0, 0, 0))
            entry.external_attr = (0o100000 | mode) << 16
            entry.compress_type = zipfile.ZIP_DEFLATED
            wheel.writestr(entry, data)
