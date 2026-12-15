# Colour science

DisplayLab separates two analyses. The **Reference Engine** reports against the industry standard and is the only analysis in version 0.1. The **Perceptual Engine** (personal observers and white points) follows in later versions. The two never share a result type. This document defines what the Reference Engine computes and how it is verified.

## Reference Engine (`reference-grayscale/1`)

### Parameters

| Parameter | Value in 0.1 |
|---|---|
| Observer | CIE 1931 2° (`CIE1931_2`) |
| White point | D65, x = 0.3127, y = 0.3290 (`D65`) |
| Standard | BT.709 primaries with the BT.1886 EOTF (`BT709_BT1886`) |

The three are independent parameters in the data model and in every report, and the engine rejects any other combination. Luminance in cd/m² is defined by the CIE 1931 V(λ) function. A Y measured with another observer is never shown as cd/m².

### Inputs

The input is a list of steps, each with a normalised signal level *V* and the measured absolute XYZ in cd/m². *V* is the **quantised** code value that was actually sent (for example code 102 of 1023 at 10 bits, not 0.1). The steps must include *V* = 0 and *V* = 1.

### Definitions

- **Black and white.** *L*<sub>W</sub> is the measured Y at *V* = 1. *L*<sub>B</sub> is the measured Y at *V* = 0, floored at 0: instrument noise can read slightly negative at black, but a display cannot emit negative light.
- **Target luminance.** The BT.1886 EOTF with the measured *L*<sub>B</sub> and *L*<sub>W</sub> and γ = 2.4 (ITU-R BT.1886, Annex 1).
- **Target colour.** D65 chromaticity at the target luminance.
- **Luminance error.** 100 · (Y − Y<sub>target</sub>) / Y<sub>target</sub>, in percent. It is undefined where Y<sub>target</sub> = 0.
- **ΔE2000.** CIEDE2000 (Sharma, Wu and Dalal, 2005) between the measured and the target colour. Both are converted to CIE L\*a\*b\* after dividing XYZ by *L*<sub>W</sub>, with D65 at Y = 1 as the reference white. ΔE2000 therefore includes the luminance error. Black is excluded from the average and maximum.
- **Chromaticity.** CIE 1931 xy and CIE 1976 u′v′. **Δu′v′** is the Euclidean distance from D65 in u′v′.
- **CCT and Duv.** Ohno (2013), computed in CIE 1960 uv with the CIE 1931 2° colour matching functions at 1 nm from 360 to 780 nm. The method matches colour-science's `uv_to_CCT_Ohno2013` (a cascade with a 1.001 spacing factor, c₁ = 3.741771·10⁻¹⁶, c₂ = 1.4388·10⁻² and a switch from the triangular to the parabolic solution at |Duv| = 0.002). `cctInRange` is false outside the method's table.
- **RGB balance.** The measured XYZ converted to linear BT.709 RGB with the normalised primary matrix (SMPTE RP 177), divided by the measured Y, in percent. A perfect D65 grey gives 100 % for each channel.
- **Point gamma.** ln(Y / *L*<sub>W</sub>) / ln(*V*), for 0 < *V* < 1.
- **Low signal.** Below a luminance threshold (0.05 cd/m² by default, or the instrument's own floor if higher), chromaticity, CCT, RGB balance and point gamma are not reported. At that level a colorimeter's chromaticity is dominated by noise. Luminance and ΔE2000 are still reported.
- **Drift.** The white drift check compares the final white measurement with the first: ΔY in percent and Δu′v′, with the elapsed time.

### Implementation

`internal/colorcore` implements the maths in plain Go with no third-party numerics. The CIE 1931 2° colour matching functions are generated into `cmf_cie1931_data.go` from colour-science, so both sides use identical tabulated data. `internal/colorcore` also contains functions that the 0.1 analysis does not use yet but that are verified now for later versions: ΔE76, PQ (SMPTE ST 2084) and its inverse, BT.2020 matrices, ICtCp and ΔE ITP (ITU-R BT.2124).

## Verification against colour-science

`tools/golden/generate.py` generates the golden files with **colour-science 0.4.7** and **numpy 2.5.5** (pinned with hashes in `tools/golden/requirements.txt`) from the fixed seed 20261215. It writes:

- `testdata/golden/colorcore.json`: 200 chromaticity conversions, 100 xyY→XYZ, 200 Lab, 300 ΔE76/ΔE2000 pairs, 120 CCT/Duv, 150 BT.1886, 150 PQ, 150 ICtCp/ΔE ITP cases, and the BT.709, BT.2020 and P3-D65 matrices.
- `testdata/golden/reference_grayscale.json`: 14 complete 20-step grayscale analyses computed independently in Python, including xy and the summary (average and worst ΔE2000, worst Δu′v′, average gamma). Each has a random white level, a black level (zero in some cases), a gamma between 2.2 and 2.6, and chromaticity errors. Two use 10-bit quantised signal levels with a black reading that noise pushed slightly below zero.
- `internal/colorcore/cmf_cie1931_data.go`: the colour matching functions.

CI regenerates all three. The colour matching functions must be byte-identical. Every number in the JSON files must agree with the committed value within 1·10⁻⁹ relative (1·10⁻¹² absolute; 1 mK for CCT, whose search amplifies tiny input differences), with identical structure and text. Bytes are not required to match because numpy picks SIMD code paths by CPU, which changes the last digits of iterative results such as CCT (around 10⁻¹³ relative). `tools/golden/compare.py` performs this check.

### Tolerances

The Go results must match colour-science within these tolerances. A value passes when |Δ| ≤ max(*atol*, *rtol* · |expected|).

| Quantity | Relative (*rtol*) | Absolute (*atol*), for values near zero |
|---|---|---|
| CCT | – | 0.1 K (identical calculation method) |
| Chromaticity, matrix entries | 1·10⁻⁶ | 1·10⁻¹² |
| XYZ, luminance | 1·10⁻⁶ | 1·10⁻⁹ cd/m² |
| L\*a\*b\*, ΔE76, ΔE2000 | 1·10⁻⁶ | 1·10⁻⁹ |
| Duv, Δu′v′, luminance error, gamma, RGB balance | 1·10⁻⁶ | 1·10⁻⁹ |
| PQ | 1·10⁻⁶ | 1·10⁻¹² |
| ΔE ITP | 1·10⁻⁶ | 1·10⁻⁶ (the metric is scaled by 720) |

In practice the differences are at the level of floating-point rounding, far inside these limits.

## References

- CIE 15:2018, *Colorimetry*, 4th edition.
- ITU-R BT.709-6, *Parameter values for the HDTV standards*.
- ITU-R BT.1886, *Reference electro-optical transfer function for flat panel displays*.
- ITU-R BT.2100-2 and SMPTE ST 2084, PQ.
- ITU-R BT.2124, *Objective metric for the assessment of the potential visibility of colour differences in television* (ΔE ITP).
- G. Sharma, W. Wu, E. N. Dalal (2005), "The CIEDE2000 color-difference formula: Implementation notes, supplementary test data, and mathematical observations", *Color Research & Application* 30(1).
- Y. Ohno (2013), "Practical use and calculation of CCT and Duv", *LEUKOS* 10(1).
- SMPTE RP 177-1993, *Derivation of basic television color equations*.
- Colour Developers, [colour-science](https://www.colour-science.org/), version 0.4.7.
