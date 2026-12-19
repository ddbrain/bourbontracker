#!/usr/bin/env python3
"""
Generate pkg/nc/wake/stores.go from geocoded addresses
"""
import json
import math
import sys

HEADER = '''package wake

import "github.com/ddbrain/bourbontracker/pkg/tracker"

// Store coordinates for Wake County ABC stores
var storeCoordinates = map[string]tracker.Location{
'''

FOOTER = '''}

// getStoreLocation returns the coordinates for a store address
func getStoreLocation(address string) (tracker.Location, bool) {
	if loc, ok := storeCoordinates[address]; ok {
		return loc, true
	}
	// Return zero coordinates if not found
	return tracker.Location{Latitude: 0, Longitude: 0}, false
}
'''

def main():
    if len(sys.argv) != 3:
        print("Usage: generate-stores-go.py <input_json> <output_go>")
        sys.exit(1)

    input_file = sys.argv[1]
    output_file = sys.argv[2]

    # Load geocoded data
    with open(input_file, 'r') as f:
        stores = json.load(f)

    # Generate Go code
    lines = [HEADER]

    # Sort addresses for consistent output
    for address in sorted(stores.keys()):
        coords = stores[address]
        # Coordinates come from a geocoding API: require finite numbers in range.
        lat = float(coords['lat'])
        lon = float(coords['lon'])
        if not (math.isfinite(lat) and math.isfinite(lon) and -90 <= lat <= 90 and -180 <= lon <= 180):
            sys.exit(f"invalid coordinates for {address!r}: {coords!r}")

        # Addresses are scraped from wakeabc.com. json.dumps emits a double-quoted
        # string with every quote, backslash and control character escaped, which
        # is also a valid Go string literal, so an address cannot break out of it.
        go_string = json.dumps(address, ensure_ascii=True)

        line = f'\t{go_string}: {{Latitude: {lat!r}, Longitude: {lon!r}}},\n'
        lines.append(line)

    lines.append(FOOTER)

    # Write output
    with open(output_file, 'w') as f:
        f.writelines(lines)

    print(f"   ✅ Generated {output_file} with {len(stores)} stores")

if __name__ == '__main__':
    main()
