## Why

Two Gateway processes can serve the same stack, and a retiring metric pipeline can overlap its replacement within one process. Their cumulative counters and histograms currently have the same series identity at the customer destination.

## What Changes

Give each customer metric pipeline its own opaque writer identity. Document the two exported resource attributes and how to aggregate rates across writers.
