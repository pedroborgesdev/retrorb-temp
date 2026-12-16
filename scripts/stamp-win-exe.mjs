import { existsSync, readFileSync, renameSync, unlinkSync, writeFileSync } from 'node:fs';
import { basename, resolve } from 'node:path';
import * as ResEdit from 'resedit';

function parseSemverTuple(rawVersion) {
  const match = /^(\d+)\.(\d+)\.(\d+)/.exec(String(rawVersion || '').trim());
  if (!match) return [0, 1, 0, 0];
  return [Number(match[1]), Number(match[2]), Number(match[3]), 0];
}

export async function stampWindowsExecutable(exePath, options = {}) {
  const root = options.root || process.cwd();
  const pkgPath = resolve(root, 'package.json');
  const pkg = existsSync(pkgPath) ? JSON.parse(readFileSync(pkgPath, 'utf8')) : {};
  const version = String(pkg.version || '0.1.0');
  const [major, minor, patch, build] = parseSemverTuple(version);
  const company =
    typeof pkg.author === 'string'
      ? pkg.author
      : typeof pkg.author?.name === 'string'
        ? pkg.author.name
        : 'Retrorb';

  const description = options.description || 'Retrorb';
  const productName = options.productName || 'Retrorb';
  const internalName = options.internalName || 'Retrorb';
  const originalFilename = options.originalFilename || basename(exePath);
  const iconPath = options.iconPath || resolve(root, 'public/icons/retrorb.ico');

  const rawExe = readFileSync(exePath);
  const exe = ResEdit.NtExecutable.from(rawExe, { ignoreCert: true });
  const res = ResEdit.NtExecutableResource.from(exe);

  if (existsSync(iconPath)) {
    const iconFile = ResEdit.Data.IconFile.from(readFileSync(iconPath));
    ResEdit.Resource.IconGroupEntry.replaceIconsForResource(
      res.entries,
      1,
      1033,
      iconFile.icons.map((item) => item.data),
    );
  }

  const existingVI = ResEdit.Resource.VersionInfo.fromEntries(res.entries);
  const vi = existingVI[0] ?? ResEdit.Resource.VersionInfo.createEmpty();
  vi.setFileVersion(major, minor, patch, build, 1033);
  vi.setProductVersion(major, minor, patch, build, 1033);
  vi.setStringValues(
    { lang: 1033, codepage: 1200 },
    {
      CompanyName: company,
      FileDescription: description,
      FileVersion: version,
      InternalName: internalName,
      OriginalFilename: originalFilename,
      ProductName: productName,
      ProductVersion: version,
    },
  );
  vi.outputToResourceEntries(res.entries);

  res.outputResource(exe);
  const outBuf = Buffer.from(exe.generate());
  const tmpPath = `${exePath}.stamped.tmp`;
  try {
    writeFileSync(tmpPath, outBuf);
    renameSync(tmpPath, exePath);
  } catch (err) {
    if (existsSync(tmpPath)) {
      try { unlinkSync(tmpPath); } catch {}
    }
    throw err;
  }
}
