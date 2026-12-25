---
title: AWS
description: Two tags mark each resource. Your IAM decides who changes it.
---
Your cloud already decides who may act on a resource by the tags on it. This
is attribute-based access control, [ABAC](https://docs.aws.amazon.com/IAM/latest/UserGuide/introduction_attribute-based-access-control.html). The check happens at the moment of access. Many
organisations already scope their roles this way.
IAM checks each call. The tool decides which calls to make, and OpenTofu
decides that from its state file. choudoufu decides from the same tags your IAM
reads, before every action.

- [Adopt](/choudoufu/aws/adopt/): bring resources under management.
- [Gate](/choudoufu/aws/gate/): scope roles by the owner tag.
- [Operate](/choudoufu/aws/operate/): rename, remove, scale, apply from CI.
- [Compatibility](/choudoufu/aws/compatibility/): what plans.
