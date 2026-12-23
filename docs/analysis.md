# What the numbers mean

- Net output equals the increase in discharge magnitude minus the increase in charge. Input during a drive includes regenerative braking. A net recharge is shown separately.
- A discharge of at least 70 percentage points enables a linear full-window estimate. For example, 64 ÷ 0.90 gives 71.1 kWh. This assumes equal energy per displayed percentage point. The cutoff and plausibility checks are heuristics. They have not been validated across different battery designs.
- Temperature, balancing, reserves and load affect comparisons. Neither a drive projection nor a gateway estimate establishes certified state of health.

## Reference and channel limits

The snapshot ratio divides the gateway’s maximum energy estimate by a fixed **77 kWh**. Packtrace does not look up the original capacity from the VIN. If your pack has a different reference capacity, disregard the percentage. For example, a 50 kWh reading gives 64.9% against this reference even if the pack was rated at 50 kWh when new.

The current parser recognizes cell voltage channels 1–96 and temperature channels 1–24. The maps show channel numbers in order. A dash means no usable reading was available for that position. A vehicle may have fewer channels, and readings above these limits are ignored.

These reports do not certify battery health, clear faults, establish a fleet benchmark or determine warranty eligibility.
