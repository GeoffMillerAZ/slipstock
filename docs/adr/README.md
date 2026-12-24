# Decisions

A record explains a choice that is costly to reverse or likely to be argued again. [The design](../design.md) says how slipstock
works. A replaced record stays and names the one that replaces it.

| ID | Status | Decision | Revisit when |
|---|---|---|---|
| [0001](0001-copies-instead-of-modules.md) | Accepted | A project carries copies of the packages it uses | Go lets strangers build a module with private requirements |
| [0002](0002-closed-by-default-for-public-projects.md) | Accepted | A public project can take only what the kit's owner lists | Owners routinely list everything |
| [0003](0003-functional-source-license.md) | Accepted | slipstock is under FSL-1.1-ALv2, and its package `verify` under Apache 2.0 | The license stops a use the maintainer wants, or another package is copied as often as `verify` |

To propose one, copy the headings of a record, take the next number, set the status to "Proposed" and add a row here.
