# airports.tsv.gz — where it comes from

- **Source:** OurAirports, https://ourairports.com/data/ — files `airports.csv` and `airport-frequencies.csv`
  (mirror https://davidmegginson.github.io/ourairports-data/).
- **Licence:** public domain ("All data is released to the Public Domain, and comes with no guarantee of accuracy or
  fitness for use"). Credit is welcome, not required.
- **Downloaded:** 2026-12-02. SHA-256 of the inputs: `airports.csv`
  `8668bf306136f876632932c2d111bfdad26d4f386b201a75eeafef2f9c684e67` (12 767 386 bytes), `airport-frequencies.csv`
  `8dfac3841892bb72b570181b0da821288f4fe902137e59e14ad3fc698da46f7d` (1 303 449 bytes).
- **Content:** 10 806 airports (not closed) with at least one frequency between 118 and 137 MHz, and only those
  27 152 frequencies.
- **Not for navigation.** The data is community-maintained and may be out of date; it only suggests what to listen to.

## Regenerating

```
go run ./suggest/gen/main.go -airports airports.csv -frequencies airport-frequencies.csv -date YYYY-MM-DD
```

The output is deterministic (sorted, gzip without a timestamp). Update the date, hashes and counts above;
`TestEmbeddedFrequencyDatasetIsValid` checks that this file names the date written in the data header.

## Format

gzip'd UTF-8 text, tab-separated, one record per line:

```
# fd-airband nearby frequencies v1<TAB>source=OurAirports<TAB>date=YYYY-MM-DD<TAB>airports=N<TAB>frequencies=M
IDENT<TAB>TYPE<TAB>LAT<TAB>LON<TAB>COUNTRY<TAB>NAME          an airport (decimal degrees, 5 decimals)
<TAB>KIND<TAB>MHZ<TAB>DESCRIPTION                             one of its frequencies (MHz with 3 decimals)
```

Airports are sorted by ident; an airport's frequencies follow it, sorted by frequency.
