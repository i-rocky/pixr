#!/usr/bin/env python3
"""Regenerate the image fixtures used by the pkg/image tests.

Requires ImageMagick 7 (`magick`, built with HEIC, AVIF, WebP and JPEG 2000
support), ffmpeg built with libjxl, and Python 3 with Pillow. The fixtures are
committed, so this only needs to run when they change:

    python3 pkg/image/testdata/generate.py
"""

import os
import shutil
import struct
import subprocess

from PIL import Image, ImageCms, ImageDraw

HERE = os.path.dirname(os.path.abspath(__file__))
W, H = 96, 64


def path(name):
    return os.path.join(HERE, name)


def run(*args):
    subprocess.run(args, check=True, stdout=subprocess.DEVNULL)


def reference():
    """A non-square image whose orientation is obvious: a horizontal
    red-to-blue gradient, a green block in the top-left corner and a yellow
    bar along the bottom."""
    im = Image.new("RGB", (W, H))
    px = im.load()
    for x in range(W):
        t = x / (W - 1)
        for y in range(H):
            px[x, y] = (round(255 * (1 - t)), 40, round(255 * t))
    d = ImageDraw.Draw(im)
    d.rectangle([4, 4, 27, 23], fill=(0, 200, 0))
    d.rectangle([0, H - 10, W - 1, H - 1], fill=(240, 220, 0))
    return im


def with_alpha(im):
    """Opaque ellipse in the middle, fully transparent corners."""
    mask = Image.new("L", im.size, 0)
    ImageDraw.Draw(mask).ellipse([8, 4, W - 9, H - 5], fill=255)
    out = im.convert("RGBA")
    out.putalpha(mask)
    return out


# --- HEIF box patching -------------------------------------------------------
# ImageMagick cannot write irot/imir properties, so add them to an encoded file.


def boxes(data, start, end):
    i = start
    while i < end:
        size, typ = struct.unpack(">I4s", data[i:i + 8])
        yield i, size, typ.decode()
        i += size


def find(data, start, end, typ):
    for i, size, t in boxes(data, start, end):
        if t == typ:
            return i, size
    raise KeyError(typ)


def add_heif_property(src, dst, prop):
    """Append property box `prop` to ipco and associate it (as essential)
    with the primary item, fixing every size and iloc offset it moves."""
    data = bytearray(open(src, "rb").read())
    meta, meta_size = find(data, 0, len(data), "meta")
    body = meta + 12  # meta is a FullBox
    iprp, iprp_size = find(data, body, meta + meta_size, "iprp")
    ipco, ipco_size = find(data, iprp + 8, iprp + iprp_size, "ipco")
    ipma, ipma_size = find(data, iprp + 8, iprp + iprp_size, "ipma")
    pitm, _ = find(data, body, meta + meta_size, "pitm")
    primary = struct.unpack(">H", data[pitm + 12:pitm + 14])[0]

    prop_index = sum(1 for _ in boxes(data, ipco + 8, ipco + ipco_size)) + 1

    # Rebuild ipma with the new association for the primary item.
    version, flags = data[ipma + 8], int.from_bytes(data[ipma + 9:ipma + 12], "big")
    big_index = flags & 1
    p = ipma + 12
    count = struct.unpack(">I", data[p:p + 4])[0]
    p += 4
    entries = bytearray(data[ipma + 8:ipma + 16])
    for _ in range(count):
        id_len = 2 if version < 1 else 4
        item_id = int.from_bytes(data[p:p + id_len], "big")
        n = data[p + id_len]
        assoc_len = 2 if big_index else 1
        assocs = data[p + id_len + 1:p + id_len + 1 + n * assoc_len]
        p += id_len + 1 + n * assoc_len
        if item_id == primary:
            n += 1
            assocs += (0x8000 | prop_index).to_bytes(2, "big") if big_index else bytes([0x80 | prop_index])
        entries += item_id.to_bytes(id_len, "big") + bytes([n]) + assocs
    new_ipma = struct.pack(">I4s", 8 + len(entries), b"ipma") + entries

    grow = len(prop) + len(new_ipma) - ipma_size
    out = bytearray()
    out += data[:ipco + ipco_size] + prop
    if ipma > ipco:
        out += data[ipco + ipco_size:ipma] + new_ipma + data[ipma + ipma_size:]
    else:
        raise RuntimeError("ipma before ipco is not handled")
    for box_start, old in ((meta, meta_size), (iprp, iprp_size), (ipco, ipco_size)):
        extra = len(prop) if box_start == ipco else grow
        out[box_start:box_start + 4] = struct.pack(">I", old + extra)

    # Shift file offsets in iloc for data stored after meta.
    iloc, _ = find(out, body, meta + meta_size + grow, "iloc")
    q = iloc + 8
    ver = out[q]
    q += 4
    sizes = out[q] << 8 | out[q + 1]
    off_sz, len_sz, base_sz = sizes >> 12, (sizes >> 8) & 15, (sizes >> 4) & 15
    idx_sz = sizes & 15 if ver in (1, 2) else 0
    q += 2
    n_items = struct.unpack(">H" if ver < 2 else ">I", out[q:q + (2 if ver < 2 else 4)])[0]
    q += 2 if ver < 2 else 4

    def shift(pos, size):
        if size:
            v = int.from_bytes(out[pos:pos + size], "big")
            if v >= meta + meta_size:
                out[pos:pos + size] = (v + grow).to_bytes(size, "big")

    for _ in range(n_items):
        q += 2 if ver < 2 else 4  # item id
        method = 0
        if ver in (1, 2):
            method = (out[q] << 8 | out[q + 1]) & 15
            q += 2
        q += 2  # data reference index
        base_pos = q
        base = int.from_bytes(out[q:q + base_sz], "big") if base_sz else 0
        q += base_sz
        extents = struct.unpack(">H", out[q:q + 2])[0]
        q += 2
        if method == 0 and base_sz and base >= meta + meta_size:
            shift(base_pos, base_sz)
            base_shifted = True
        else:
            base_shifted = False
        for _ in range(extents):
            q += idx_sz
            if method == 0 and not base_shifted:
                shift(q, off_sz)
            q += off_sz + len_sz
    open(dst, "wb").write(out)


def heif_property(typ, value):
    return struct.pack(">I4sB", 9, typ.encode(), value)


# --- fixtures -----------------------------------------------------------------


def main():
    ref = reference()
    ref.save(path("ref.png"))
    alpha = with_alpha(ref)
    alpha.save(path("ref_alpha.png"))

    ref.save(path("ref.jpg"), quality=95)
    run("magick", path("ref.png"), path("ref.gif"))
    run("magick", path("ref.png"), path("ref.bmp"))
    run("magick", path("ref.png"), path("ref.tiff"))
    run("magick", path("ref.png"), "-quality", "95", path("ref.webp"))
    run("magick", path("ref_alpha.png"), "-define", "webp:lossless=true", path("ref_alpha.webp"))
    run("magick", path("ref.png"), "-quality", "90", path("ref.avif"))
    run("magick", path("ref.png"), "-quality", "90", "-depth", "8", path("ref.heic"))
    run("magick", path("ref.png"), "-quality", "90", "-depth", "10", path("ref_10bit.heic"))
    run("magick", path("ref.png"), path("ref.jp2"))
    run("ffmpeg", "-loglevel", "error", "-y", "-i", path("ref.png"), "-pix_fmt", "rgb24",
        "-c:v", "libjxl", "-distance", "1", path("ref_lossy.jxl"))
    run("ffmpeg", "-loglevel", "error", "-y", "-i", path("ref.png"), "-pix_fmt", "rgb48le",
        "-c:v", "libjxl", "-distance", "0", path("ref_16bit.jxl"))
    run("magick", path("ref_alpha.png"), "-resize", "48x48!", path("ref.ico"))

    # EXIF orientation 6 (display = stored pixels rotated 90° clockwise):
    # store the reference rotated 90° counter-clockwise.
    exif = Image.Exif()
    exif[0x0112] = 6
    ref.rotate(90, expand=True).save(path("rot6.jpg"), quality=95, exif=exif.tobytes())

    # HEIC irot angle 1 (display = stored pixels rotated 90° counter-clockwise):
    # store the reference rotated 90° clockwise.
    tmp = path("tmp.png")
    ref.rotate(-90, expand=True).save(tmp)
    run("magick", tmp, "-quality", "90", "-depth", "8", path("tmp.heic"))
    add_heif_property(path("tmp.heic"), path("irot.heic"), heif_property("irot", 1))
    # HEIC imir axis 0 (libheif: flip top-bottom): store the reference flipped.
    ref.transpose(Image.FLIP_TOP_BOTTOM).save(tmp)
    run("magick", tmp, "-quality", "90", "-depth", "8", path("tmp.heic"))
    add_heif_property(path("tmp.heic"), path("imir.heic"), heif_property("imir", 0))
    # AVIF uses the same irot property.
    ref.rotate(-90, expand=True).save(tmp)
    run("magick", tmp, "-quality", "90", path("tmp.avif"))
    add_heif_property(path("tmp.avif"), path("irot.avif"), heif_property("irot", 1))
    # WebP with EXIF orientation 6.
    ref.rotate(90, expand=True).save(path("rot6.webp"), quality=95, exif=exif.tobytes())
    os.remove(tmp)
    os.remove(path("tmp.heic"))
    os.remove(path("tmp.avif"))

    # Embedded ICC profiles.
    icc = ImageCms.ImageCmsProfile(ImageCms.createProfile("sRGB")).tobytes()
    ref.save(path("icc.jpg"), quality=95, icc_profile=icc)
    ref.save(path("icc.png"), icc_profile=icc)
    open(path("icc.bin"), "wb").write(icc)

    # Three-frame animation: red, green with a transparent hole, blue.
    frames = []
    for i, c in enumerate([(255, 0, 0, 255), (0, 255, 0, 255), (0, 0, 255, 255)]):
        f = Image.new("RGBA", (40, 30), c)
        if i == 1:
            ImageDraw.Draw(f).rectangle([10, 10, 29, 19], fill=(0, 0, 0, 0))
        frames.append(f)
    frames[0].save(path("anim.gif"), save_all=True, append_images=frames[1:],
                   duration=[200, 300, 400], loop=0, disposal=2)
    run("magick", path("anim.gif"), "-coalesce", "-define", "webp:lossless=true", path("anim.webp"))

    # Content sniffing: a WebP named .jpg, and a PNG without an extension.
    shutil.copy(path("ref.webp"), path("webp_named.jpg"))
    shutil.copy(path("ref.png"), path("noext"))
    # A truncated PNG must produce an error, not a crash.
    data = open(path("ref.png"), "rb").read()
    open(path("truncated.png"), "wb").write(data[: len(data) // 2])


if __name__ == "__main__":
    main()
