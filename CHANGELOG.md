# Changelog
All notable changes to this project will be documented in this file. See [conventional commits](https://www.conventionalcommits.org/) for commit guidelines.

- - -
## [v1.4.1](https://github.com/PChaparro/serpentarius/compare/49d1deab5916c16fc32e061dbdfcc1f8d4bdf14a..v1.4.1) - 2026-11-30
#### Bug Fixes
- (**pdf**) disable Chromium background egress and make warm browsers configurable (#29) - ([49d1dea](https://github.com/PChaparro/serpentarius/commit/49d1deab5916c16fc32e061dbdfcc1f8d4bdf14a)) - Pedro Chaparro

- - -

## [v1.4.0](https://github.com/PChaparro/serpentarius/compare/d06775442a345f32bc0dd1f9ce5e87071ba01bd0..v1.4.0) - 2026-11-29
#### Features
- (**pdf**) rebuild the Chromium page pool with leases and request limits (#27) - ([d067754](https://github.com/PChaparro/serpentarius/commit/d06775442a345f32bc0dd1f9ce5e87071ba01bd0)) - Pedro Chaparro

- - -

## [v1.3.0](https://github.com/PChaparro/serpentarius/compare/b72ebc395afb1ef9f7c8b5b325caf0c895fcb453..v1.3.0) - 2026-11-07
#### Features
- (**pdf**) make Chromium sandbox configurable and handle launch errors (#25) - ([b72ebc3](https://github.com/PChaparro/serpentarius/commit/b72ebc395afb1ef9f7c8b5b325caf0c895fcb453)) - Pedro Chaparro

- - -

## [v1.2.0](https://github.com/PChaparro/serpentarius/compare/5e2b85c8956ebf4207275eb6ee11c08888e94f20..v1.2.0) - 2026-10-31
#### Features
- (**shared**) close idle Redis client (#23) - ([5e2b85c](https://github.com/PChaparro/serpentarius/commit/5e2b85c8956ebf4207275eb6ee11c08888e94f20)) - Pedro Chaparro

- - -

## [v1.1.0](https://github.com/PChaparro/serpentarius/compare/2284e6a92c2f6a21f140eb0cbdf12fe85af8a57c..v1.1.0) - 2026-10-17
#### Features
- customize port via env var (#21) - ([f36ac18](https://github.com/PChaparro/serpentarius/commit/f36ac187e6320758c8226e107a5fced0b4c6b69e)) - Pedro Chaparro
#### Build system
- (**containerfile**) unpin chromium and remove upx (#20) - ([2284e6a](https://github.com/PChaparro/serpentarius/commit/2284e6a92c2f6a21f140eb0cbdf12fe85af8a57c)) - Pedro Chaparro

- - -

## [v1.0.0](https://github.com/PChaparro/serpentarius/compare/860427f70ae1b28efbdddfdd33bf9fa9f0faaca0..v1.0.0) - 2026-10-16
#### Features
- ![BREAKING](https://img.shields.io/badge/BREAKING-red) (**pdf**) redesign PDF API contract, add unit/e2e coverage and CI (#18) - ([137b2db](https://github.com/PChaparro/serpentarius/commit/137b2db47266ca763938e7d7eab8cc35bfd624f1)) - Pedro Chaparro
#### Tests
- (**pdf**) generate pdf returning URL (#15) - ([860427f](https://github.com/PChaparro/serpentarius/commit/860427f70ae1b28efbdddfdd33bf9fa9f0faaca0)) - Pedro Chaparro
#### Miscellaneous Chores
- bump dependencies, container images and workflows (#17) - ([33f619e](https://github.com/PChaparro/serpentarius/commit/33f619e6a06ad74f6732335a1c905135408b14b6)) - Pedro Chaparro

- - -

## [v0.5.1](https://github.com/PChaparro/serpentarius/compare/b0c1cba21b6c7486705b3f8958427f43bf26fd8f..v0.5.1) - 2025-05-25
#### Bug Fixes
- **(pdf)** check file existence in S3 using HeadObject instead of GET request (#13) - ([b0c1cba](https://github.com/PChaparro/serpentarius/commit/b0c1cba21b6c7486705b3f8958427f43bf26fd8f)) - Pedro Chaparro

- - -

## [v0.5.0](https://github.com/PChaparro/serpentarius/compare/3b02b9b29d4e8e65c80535ab1d5f3b7228296b01..v0.5.0) - 2025-05-25
#### Features
- **(pdf)** automatically close idle pages and browsers (#10) - ([3b02b9b](https://github.com/PChaparro/serpentarius/commit/3b02b9b29d4e8e65c80535ab1d5f3b7228296b01)) - Pedro Chaparro

- - -

## [v0.4.0](https://github.com/PChaparro/serpentarius/compare/30dd12bf60ebb614c970cbc9e8e12123cf38cefc..v0.4.0) - 2025-05-18
#### Features
- authenticate with http headers (#7) - ([8800909](https://github.com/PChaparro/serpentarius/commit/88009095568f18e62de2112b456c249f0f7b43d6)) - Pedro Chaparro
#### Performance Improvements
- use global pool of pages (#4) - ([30dd12b](https://github.com/PChaparro/serpentarius/commit/30dd12bf60ebb614c970cbc9e8e12123cf38cefc)) - Pedro Chaparro

- - -

## [v0.3.1](https://github.com/PChaparro/serpentarius/compare/0248073d20abf7596b904d65ac3d0331328ccdf6..v0.3.1) - 2025-05-18
#### Bug Fixes
- **(pdf)** :bug: wait for all images to load - ([4dbe569](https://github.com/PChaparro/serpentarius/commit/4dbe5692b7717706d0bcf4e08536f454fbfe3c28)) - Pedro Andrés Chaparro Quintero
- **(pdf)** :bug: handle nil pointers correctly when converting request object to DTO - ([0248073](https://github.com/PChaparro/serpentarius/commit/0248073d20abf7596b904d65ac3d0331328ccdf6)) - Pedro Andrés Chaparro Quintero

- - -

## [v0.3.0](https://github.com/PChaparro/serpentarius/compare/877549eb779962b50fed552b4f52440a1b0c197a..v0.3.0) - 2025-05-18
#### Features
- containerization & docs (#3) - ([877549e](https://github.com/PChaparro/serpentarius/commit/877549eb779962b50fed552b4f52440a1b0c197a)) - Pedro Chaparro

- - -

## [v0.2.0](https://github.com/PChaparro/serpentarius/compare/3fab028dbe6727cd94bdaa2f66a2d69af721c755..v0.2.0) - 2025-05-17
#### Features
- **(pdf)** implement caching (#2) - ([3fab028](https://github.com/PChaparro/serpentarius/commit/3fab028dbe6727cd94bdaa2f66a2d69af721c755)) - Pedro Chaparro

- - -

## [v0.1.0](https://github.com/PChaparro/serpentarius/compare/276a5fb3354da77bf4ce7703ef3bebf2dc2d5270..v0.1.0) - 2025-05-17
#### Features
- **(pdf)** generate PDF returning URL (#1) - ([c7777ac](https://github.com/PChaparro/serpentarius/commit/c7777ac1c754e7f110fcc1872c6e62acba98ec34)) - Pedro Chaparro

- - -

Changelog generated by [cocogitto](https://github.com/cocogitto/cocogitto).