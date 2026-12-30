package release

import (
	"context"
	"fmt"
)

// selectAssetContract derives the expected immutable release asset set from the
// verified source commit provenance. The marker is the standalone release
// packaging script added with the sonar-local distribution feature; legacy
// source commits do not contain it.
func selectAssetContract(ctx context.Context, client *Client, commitSHA string) (AssetContract, error) {
	if !isValidSHA(commitSHA) {
		return "", fmt.Errorf("cannot resolve release asset contract for invalid commit SHA %q", commitSHA)
	}
	exists, err := client.FileExistsAtCommit(ctx, commitSHA, standaloneSourceMarkerPath)
	if err != nil {
		return "", fmt.Errorf("resolve release asset contract from commit %s: %w", commitSHA, err)
	}
	if exists {
		return AssetContractStandalone, nil
	}
	return AssetContractLegacy, nil
}
