# IK chain format adapter

The timeline IK format now accepts a `chain` list and validates distinct joints, solver names, iteration bounds, and tolerance values. A three-joint chain is adapted to the existing two-bone runtime so authored files can migrate ahead of the arbitrary-length solver. Chains longer than three joints are rejected explicitly until that solver lands.

The adapter avoids duplicating runtime behavior while reserving the format fields needed for the follow-up implementation.
