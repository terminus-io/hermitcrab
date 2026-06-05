# K8s Deploy

## Description
Deploy an application to a Kubernetes cluster. Handles building, pushing the Docker image, and applying manifests.

## Triggers
- deploy
- kubernetes
- k8s
- deployment

## Steps

### Step 1: Build the Docker image
Action: docker build -t <registry>/<app>:<tag> .
Expected: Image builds successfully

### Step 2: Push the image to registry
Action: docker push <registry>/<app>:<tag>
Expected: Image is available in the registry

### Step 3: Apply Kubernetes manifests
Action: kubectl apply -f deploy/k8s/
Expected: All resources created or updated

### Step 4: Verify the deployment
Action: kubectl rollout status deployment/<app>
Expected: Deployment rolls out successfully

## Pitfalls
- Always set securityContext with runAsNonRoot to pass admission checks
- Check that the image registry is accessible from the cluster
- Resource limits must be set, otherwise the pod may be evicted
