## 1. Publication

- [x] 1.1 Record the selected SHA in the ops run name and extend the publication gate to verify it.
- [x] 1.2 Add the manual production publication workflow with deployment, GitHub releases and docs publication disabled.
- [x] 1.3 Require the package's full commit suffix to match checkout HEAD and verify source stamping for pushes and promotions in candidate CI.
- [x] 1.4 Exclude revisions that predate production publication and source stamping.

## 2. Documentation and verification

- [x] 2.1 Document the catalog promotion sequence and separate production pin request.
- [x] 2.2 Test the evidence gate, lint the workflows, and validate the spec change without publishing.
