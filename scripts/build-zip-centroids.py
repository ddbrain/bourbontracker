#!/usr/bin/env python3
"""Builds zip-centroids.json for the map's zip code search.

Input: the US Census Bureau ZCTA Gazetteer file (public domain), e.g.
https://www2.census.gov/geo/docs/maps-data/data/gazetteer/2024_Gazetteer/2024_Gaz_zcta_national.zip
Unzip it, then run:

    python3 -I scripts/build-zip-centroids.py 2024_Gaz_zcta_national.txt > zip-centroids.json

Only zip code areas inside a box around Virginia and North Carolina are kept
(including border areas of neighboring states), rounded to 3 decimals
(about 100 m). The page looks zip codes up in this file, so they are never
sent to a geocoding service.
"""
import csv
import json
import re
import sys

# lat/lon box around VA and NC plus a margin for neighbors who shop there.
LAT_MIN, LAT_MAX = 33.4, 39.8
LON_MIN, LON_MAX = -84.7, -75.0


def main(path):
    out = {}
    with open(path, newline="", encoding="utf-8") as f:
        reader = csv.reader(f, delimiter="\t")
        header = [h.strip() for h in next(reader)]
        geoid, lat_col, lon_col = header.index("GEOID"), header.index("INTPTLAT"), header.index("INTPTLONG")
        for row in reader:
            try:
                zip_code = row[geoid].strip()
                lat, lon = float(row[lat_col]), float(row[lon_col])
            except (IndexError, ValueError):
                continue
            if not re.fullmatch(r"[0-9]{5}", zip_code):
                continue
            if LAT_MIN <= lat <= LAT_MAX and LON_MIN <= lon <= LON_MAX:
                out[zip_code] = [round(lat, 3), round(lon, 3)]
    json.dump(dict(sorted(out.items())), sys.stdout, separators=(",", ":"))
    sys.stdout.write("\n")
    print(f"{len(out)} zip codes", file=sys.stderr)


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
