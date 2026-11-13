package vpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/authorization"
	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/az"
	"github.com/super-phenix/superphenix/internal/superphenix-api/internal/consts"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/api/publicHttp/proxy"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/config"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/crud/product"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/db/model"
	"github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller"
	ctrlutils "github.com/super-phenix/superphenix/internal/superphenix-api/pkg/services/controller/utils"
	"github.com/super-phenix/superphenix/pkg/utils/decoder"
	httpError "github.com/super-phenix/superphenix/pkg/utils/error"
	logger "github.com/super-phenix/superphenix/pkg/utils/log"

	"github.com/super-phenix/superphenix/pkg/permify-wrapper/pkg/base/v1/permission"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ListVPCs
//
//	@Summary		Retrieve all vpcs
//	@Description	Retrieve all vpcs across AZ
//	@Tags			v1, Superphenix Controller
//	@Produce		json
//	@Param			orgaId		path	string			true	"Organization ID"
//	@Param			projectId	path	string			true	"Project ID"
//	@Success		200			{array}	VPCFullResponse	"VPCs"
//	@Failure		500
//	@Router			/{orgaId}/api/spx-ctrl/{projectId}/vpc [get]
//	@Security		Bearer[OrganizationRead, ProjectVPCRead]
func (h *Service) ListVPCs(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	orga, project, code, errMsg := ctrlutils.CheckListPathParams(r)
	if code != 0 {
		httpError.Http(w, r, code).Msg(errMsg)
		return
	}

	urls := az.FindAll(orga.ID.String())

	responses, err := proxy.SendBatchProxy(r, urls, config.ApiPrefix)
	if err != nil {
		log.Err(err).Msg(consts.SpxProxyToAZFailure)
		httpError.Http(w, r, consts.SpxProxyToAZFailureCode).Msg(consts.SpxProxyToAZFailure)
		return
	}
	concatResults := ctrlutils.ConcatResponses(r.Context(), responses)

	resourcesDb, err := product.FindAllByProjectIdAndResourceType(project.ID.String(), model.ProductTypeVPC.Name)
	if err != nil {
		log.Err(err).Str("projectId", project.ID.String()).Str("resourceType", model.ProductTypeVPC.Name).Msg(consts.SpxFindAllResourcesError)
		httpError.Http(w, r, consts.SpxFindAllResourcesErrorCode).Msg(consts.SpxFindAllResourcesError)
		return
	}

	mapResourceCheck := make(map[uuid.UUID]bool)
	resources := make([]model.Product, 0)
	for _, p := range resourcesDb {
		mapResourceCheck[p.ID] = false

		// Keep only resources from available azs
		for i := range urls {
			if p.CodeAZ == urls[i].Code {
				resources = append(resources, p)
			}
		}
	}

	combineResults := combineListResult(concatResults, resources, mapResourceCheck)

	w.Header().Set("Content-Type", "application/json")
	marshal, err := json.Marshal(combineResults)
	if err != nil {
		log.Err(err).Msg(consts.SpxResponseParseFailure)
		httpError.Http(w, r, consts.SpxResponseParseFailureCode).Msg(consts.SpxResponseParseFailure)
		return
	}
	_, _ = w.Write(marshal)
}

// ListAZVPCs
//
//	@Summary		Retrieve all AZ VPCs
//	@Description	Retrieve all VPCs for a specific AZ
//	@Tags			v1, Superphenix Controller
//	@Produce		json
//	@Param			orgaId		path	string			true	"Organization ID"
//	@Param			az			path	string			true	"AZ Code"
//	@Param			projectId	path	string			true	"Project ID"
//	@Success		200			{array}	VPCFullResponse	"VPCs"
//	@Failure		500
//	@Router			/{orgaId}/api/spx-ctrl/{az}/{projectId}/vpc [get]
//	@Security		Bearer[OrganizationRead, ProjectVPCRead]
func (h *Service) ListAZVPCs(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	azDb, _, projectDb, code, errMsg := ctrlutils.CheckPathParams(r)
	if code != 0 {
		httpError.Http(w, r, code).Msg(errMsg)
		return
	}

	resp, err := proxy.SendProxy(r, azDb, config.ApiPrefix, http.NoBody)
	if err != nil {
		log.Error().Err(err).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
	} else if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		log.Error().Str("path", r.URL.Path).Str("status", resp.Status).Int("statusCode", resp.StatusCode).Str("az", azDb.Code).Msg("Request on superphenix-controller failed")
	}
	concatResults := ctrlutils.ConcatResponses(r.Context(), map[string]*http.Response{azDb.Code: resp})

	resources, err := product.FindAllByProjectIdAndResourceTypeAndCodeAZ(projectDb.ID.String(), model.ProductTypeVPC.Name, azDb.Code)
	if err != nil {
		log.Err(err).
			Str("projectId", projectDb.ID.String()).
			Str("resourceType", model.ProductTypeVPC.Name).
			Msg(consts.SpxFindAllResourcesError)
		httpError.Http(w, r, consts.SpxFindAllResourcesErrorCode).Msg(consts.SpxFindAllResourcesError)
		return
	}

	mapResourceCheck := make(map[uuid.UUID]bool)
	for _, p := range resources {
		mapResourceCheck[p.ID] = false
	}

	combineResults := combineListResult(concatResults, resources, mapResourceCheck)

	w.Header().Set("Content-Type", "application/json")
	marshal, err := json.Marshal(combineResults)
	if err != nil {
		log.Err(err).Msg(consts.SpxResponseParseFailure)
		httpError.Http(w, r, consts.SpxResponseParseFailureCode).Msg(consts.SpxResponseParseFailure)
		return
	}
	_, _ = w.Write(marshal)
}

// GetVPC
//
//	@Summary		Get vpc
//	@Description	Get vpc by Effective ID
//	@Tags			v1, Superphenix Controller
//	@Produce		json
//	@Param			orgaId		path		string			true	"Organization ID"
//	@Param			az			path		string			true	"AZ Code"
//	@Param			projectId	path		string			true	"Project ID"
//	@Param			effectiveId	path		string			true	"VPC EID"
//	@Success		200			{object}	VPCFullResponse	"VPC"
//	@Failure		404
//	@Failure		500
//	@Router			/{orgaId}/api/spx-ctrl/{az}/{projectId}/vpc/{effectiveId} [get]
//	@Security		Bearer[OrganizationRead, ProjectVPCRead]
func (h *Service) GetVPC(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	azDb, _, projectEntity, code, errMsg := ctrlutils.CheckPathParams(r)
	if code != 0 {
		httpError.Http(w, r, code).Msg(errMsg)
		return
	}

	if !ctrlutils.CheckProductBelongsToProject(w, r, projectEntity.ID, azDb.Code, model.ProductTypeVPC.Name) {
		return
	}

	resp, err := proxy.SendProxy(r, azDb, config.ApiPrefix, http.NoBody)
	if err != nil {
		log.Error().Err(err).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
	} else {
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
			log.Error().Str("path", r.URL.Path).Str("status", resp.Status).Int("statusCode", resp.StatusCode).Str("az", azDb.Code).Msg("Request on superphenix-controller failed")
		}
	}

	resourceEId := chi.URLParam(r, "effectiveId")
	dbProduct, dbErr := product.FindByEId(resourceEId)

	productResponse, azResult, outcome := controller.ResolveProductResponse(r.Context(), azDb.Code, resp, dbProduct, dbErr)

	// If we can't find either spx-ctrl or db info
	if outcome == controller.MergeNotFound {
		log.Error().Str("effectiveId", resourceEId).Msg(consts.SpxResourceNotFound)
		httpError.Http(w, r, http.StatusNotFound).Str("eid", resourceEId).Msg(consts.SpxResourceNotFound)
		return
	}

	result := VPCFullResponse{ProductResponse: productResponse}
	if azResult != nil {
		result.Vpc = azResult["vpc"]
	}

	w.Header().Set("Content-Type", "application/json")
	marshal, err := json.Marshal(result)
	if err != nil {
		log.Err(err).Msg(consts.SpxResponseParseFailure)
		httpError.Http(w, r, consts.SpxResponseParseFailureCode).Msg(consts.SpxResponseParseFailure)
		return
	}
	_, _ = w.Write(marshal)
}

// CreateVPC
//
//	@Summary		Create vpc
//	@Description	Create a new vpc
//	@Tags			v1, Superphenix Controller
//	@Accept			json
//	@Produce		json
//	@Param			orgaId		path		string			true	"Organization ID"
//	@Param			az			path		string			true	"AZ Code"
//	@Param			projectId	path		string			true	"Project ID"
//	@Param			Body		body		CreateVPCBody	true	"VPC info"
//	@Success		200			{object}	controller.CreateResponse
//	@Failure		400
//	@Failure		404
//	@Failure		500
//	@Router			/{orgaId}/api/spx-ctrl/{az}/{projectId}/vpc [post]
//	@Security		Bearer[OrganizationRead, ProjectVPCWrite]
func (h *Service) CreateVPC(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	// Fetch and check all required information
	azDb, org, projectEntity, code, errMsg := ctrlutils.CheckPathParams(r)
	if code != 0 {
		httpError.Http(w, r, code).Msg(errMsg)
		return
	}

	// Create the product in DB
	var body CreateVPCBody
	if err := decoder.HandleHTTPJSON(w, r, &body, h.cfg.PublicHTTP.MaxBodySize); err != nil {
		return
	}

	vpc, m, err := controller.CreateIntoDb(r.Context(), body.General.ProductName, model.ProductTypeVPC.Name, azDb.Code, org.ID, projectEntity.ID)
	if err != nil {
		log.Err(err).Msg("Failed to save product into database")
		httpError.Http(w, r, consts.SpxResourceCreationFailureCode).Msg(consts.SpxResourceCreationFailure)
		return
	}

	// Send request to superphenix-controller
	newBody := CreateVPCSpxControllerBody{
		Metadata: m,
	}

	// update body
	marshal, err := json.Marshal(newBody)
	if err != nil {
		log.Err(err).Msg("Failed to marshal body")
		httpError.Http(w, r, http.StatusBadRequest).Msg(http.StatusText(http.StatusBadRequest))
		return
	}
	resp, err := proxy.SendProxy(r, azDb, config.ApiPrefix, bytes.NewReader(marshal))
	if err != nil {
		log.Err(err).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		httpError.Http(w, r, consts.SpxProxyToAZFailureCode).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == 200 {
		controller.WriteCreateResponse(w, vpc.EffectiveID)
	} else {
		ctrlutils.CleanDb(r.Context(), vpc.ID)
		ctrlutils.HandleControllerError(w, r, resp, consts.SpxResourceCreationFailureCode, consts.SpxResourceCreationFailure)
		return
	}
}

// UpdateVPC
//
//	@Summary		Update vpc
//	@Description	Update a vpc
//	@Tags			v1, Superphenix Controller
//	@Accept			json
//	@Produce		json
//	@Param			orgaId		path	string			true	"Organization ID"
//	@Param			az			path	string			true	"AZ Code"
//	@Param			projectId	path	string			true	"Project ID"
//	@Param			Body		body	UpdateVPCBody	true	"VPC info"
//	@Success		200
//	@Failure		400
//	@Failure		404
//	@Failure		500
//	@Router			/{orgaId}/api/spx-ctrl/{az}/{projectId}/vpc/{effectiveId} [post]
//	@Security		Bearer[OrganizationRead, ProjectVPCWrite]
func (h *Service) UpdateVPC(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	// Fetch and check all required information
	azDb, _, projectEntity, code, errMsg := ctrlutils.CheckPathParams(r)
	if code != 0 {
		httpError.Http(w, r, code).Msg(errMsg)
		return
	}

	var body UpdateVPCBody
	if err := decoder.HandleHTTPJSON(w, r, &body, h.cfg.PublicHTTP.MaxBodySize); err != nil {
		return
	}
	// Check the permissions before saving anything
	newBody, err := controllerUpdateBody(body,
		authorization.CheckPermissionForRequest(r, permission.ProjectSubnetRead),
		authorization.CheckPermissionForRequest(r, permission.ProjectVPCRead))
	if err != nil {
		httpError.Http(w, r, http.StatusForbidden).Msg(err.Error())
		return
	}

	productEid := chi.URLParam(r, "effectiveId")
	vpcDb, err := controller.FindForUpdate(r.Context(), productEid, model.ProductTypeVPC.Name, azDb.Code, projectEntity.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			httpError.Http(w, r, http.StatusNotFound).Str("eid", productEid).Msg(consts.SpxResourceNotFound)
			return
		}
		log.Error().Err(err).Msg("Failed to find product for update")
		httpError.Http(w, r, consts.SpxResourceUpdateFailureCode).Msg(consts.SpxResourceUpdateFailure)
		return
	}
	// The product is only renamed once the update is accepted, so that a refused update changes nothing
	rename := func() {
		if vpcDb.ID != uuid.Nil {
			if _, err := controller.RenameProduct(r.Context(), vpcDb, body.General.ProductName); err != nil {
				httpError.Http(w, r, consts.SpxResourceUpdateFailureCode).Msg(consts.SpxResourceUpdateFailure)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
	}
	if newBody == nil {
		rename()
		return
	}

	marshal, err := json.Marshal(newBody)
	if err != nil {
		log.Err(err).Msg("Failed to marshal body")
		httpError.Http(w, r, http.StatusBadRequest).Msg(http.StatusText(http.StatusBadRequest))
		return
	}
	resp, err := proxy.SendProxy(r, azDb, config.ApiPrefix, bytes.NewReader(marshal))
	if err != nil {
		log.Err(err).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		httpError.Http(w, r, consts.SpxProxyToAZFailureCode).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
		rename()
	case http.StatusNotFound:
		httpError.Http(w, r, http.StatusNotFound).Str("eid", productEid).Msg(consts.SpxResourceNotFound)
	case http.StatusBadRequest:
		// Invalid static routes or peerings, the reason is forwarded to the user
		ctrlutils.HandleControllerError(w, r, resp, http.StatusBadRequest, consts.SpxResourceUpdateFailure)
	default:
		ctrlutils.HandleControllerError(w, r, resp, consts.SpxResourceUpdateFailureCode, consts.SpxResourceUpdateFailure)
	}
}

// errPeeringsForbidden is returned when peerings are requested without the permission to read VPCs
var errPeeringsForbidden = errors.New("VPC read permission is required to configure peerings")

// controllerUpdateBody builds the body sent to superphenix-controller, nil when there is nothing to send.
// Static routes reference subnets, they are only forwarded with the permission to read them (and replace
// the current ones). When they are absent they are cleared, unless peerings are sent: a body with only peerings
// keeps them. Peerings require the permission to read the VPCs, internal peerings are picked among them.
func controllerUpdateBody(body UpdateVPCBody, canReadSubnets, canReadVPCs bool) (*UpdateVPCSpxControllerBody, error) {
	newBody := UpdateVPCSpxControllerBody{}
	if canReadSubnets && (body.StaticRoutes != nil || body.Peerings == nil) {
		staticRoutes := body.StaticRoutes
		if staticRoutes == nil {
			staticRoutes = []StaticRoute{}
		}
		newBody.StaticRoutes = &staticRoutes
	}
	if body.Peerings != nil {
		if !canReadVPCs {
			return nil, errPeeringsForbidden
		}
		newBody.Peerings = body.Peerings
	}
	if newBody.StaticRoutes == nil && newBody.Peerings == nil {
		return nil, nil
	}
	return &newBody, nil
}

// ListVPCPeeringCandidates
//
//	@Summary		List the VPCs a VPC can peer internally with
//	@Description	List the VPCs of the same project in the same AZ as the VPC, which can be used in internal peerings
//	@Tags			v1, Superphenix Controller
//	@Produce		json
//	@Param			orgaId		path	string				true	"Organization ID"
//	@Param			az			path	string				true	"AZ Code"
//	@Param			projectId	path	string				true	"Project ID"
//	@Param			effectiveId	path	string				true	"VPC EID"
//	@Success		200			{array}	PeeringCandidate	"Candidates"
//	@Failure		403
//	@Failure		404
//	@Failure		500
//	@Router			/{orgaId}/api/spx-ctrl/{az}/{projectId}/vpc/{effectiveId}/peering/candidates [get]
//	@Security		Bearer[OrganizationRead, ProjectVPCRead]
func (h *Service) ListVPCPeeringCandidates(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	azDb, _, projectEntity, code, errMsg := ctrlutils.CheckPathParams(r)
	if code != 0 {
		httpError.Http(w, r, code).Msg(errMsg)
		return
	}

	if !ctrlutils.CheckProductBelongsToProject(w, r, projectEntity.ID, azDb.Code, model.ProductTypeVPC.Name) {
		return
	}

	resp, err := proxy.SendProxy(r, azDb, config.ApiPrefix, http.NoBody)
	if err != nil {
		log.Err(err).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		httpError.Http(w, r, consts.SpxProxyToAZFailureCode).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		httpError.Http(w, r, http.StatusNotFound).Str("eid", chi.URLParam(r, "effectiveId")).Msg(consts.SpxResourceNotFound)
		return
	default:
		ctrlutils.HandleControllerError(w, r, resp, http.StatusInternalServerError, "Failed to list peering candidates")
		return
	}

	candidates := make([]PeeringCandidate, 0)
	if err := json.NewDecoder(resp.Body).Decode(&candidates); err != nil {
		log.Err(err).Msg(consts.SpxResponseParseFailure)
		httpError.Http(w, r, consts.SpxResponseParseFailureCode).Msg(consts.SpxResponseParseFailure)
		return
	}

	// The names of the VPCs created through the API are kept in the database, GitOps ones in their labels
	resources, err := product.FindAllByProjectIdAndResourceTypeAndCodeAZ(projectEntity.ID.String(), model.ProductTypeVPC.Name, azDb.Code)
	if err != nil {
		log.Err(err).Str("projectId", projectEntity.ID.String()).Msg(consts.SpxFindAllResourcesError)
		httpError.Http(w, r, consts.SpxFindAllResourcesErrorCode).Msg(consts.SpxFindAllResourcesError)
		return
	}
	names := make(map[string]string, len(resources))
	for _, p := range resources {
		names[p.EffectiveID] = p.ProductName
	}
	for i := range candidates {
		if name, ok := names[candidates[i].EId]; ok {
			candidates[i].ProductName = name
		}
	}

	w.Header().Set("Content-Type", "application/json")
	marshal, err := json.Marshal(candidates)
	if err != nil {
		log.Err(err).Msg(consts.SpxResponseParseFailure)
		httpError.Http(w, r, consts.SpxResponseParseFailureCode).Msg(consts.SpxResponseParseFailure)
		return
	}
	_, _ = w.Write(marshal)
}

// DeleteVPC
//
//	@Summary		Delete vpc
//	@Description	Delete vpc by effective ID
//	@Tags			v1, Superphenix Controller
//	@Produce		json
//	@Param			orgaId		path	string	true	"Organization ID"
//	@Param			az			path	string	true	"AZ Code"
//	@Param			projectId	path	string	true	"Project ID"
//	@Param			effectiveId	path	string	true	"VPC EID"
//	@Success		200
//	@Failure		400
//	@Failure		404
//	@Failure		500
//	@Router			/{orgaId}/api/spx-ctrl/{az}/{projectId}/vpc/{effectiveId} [delete]
//	@Security		Bearer[OrganizationRead, ProjectVPCWrite]
func (h *Service) DeleteVPC(w http.ResponseWriter, r *http.Request) {
	log := logger.GetLogger(r.Context())
	azDb, _, projectEntity, code, errMsg := ctrlutils.CheckPathParams(r)
	if code != 0 {
		httpError.Http(w, r, code).Msg(errMsg)
		return
	}

	if !ctrlutils.CheckProductBelongsToProject(w, r, projectEntity.ID, azDb.Code, model.ProductTypeVPC.Name) {
		return
	}

	resp, err := proxy.SendProxy(r, azDb, config.ApiPrefix, http.NoBody)
	if err != nil {
		log.Err(err).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		httpError.Http(w, r, consts.SpxProxyToAZFailureCode).Str("az", azDb.Code).Msg(consts.SpxProxyToAZFailure)
		return
	}
	defer resp.Body.Close()

	// If the product was deleted by the controller or no longer exists.
	if resp.StatusCode == 200 || resp.StatusCode == 404 {
		productEId := chi.URLParam(r, "effectiveId")
		rowsAffected, err := product.DeleteByEIdAndAZCodeAndProject(productEId, azDb.Code, projectEntity.ID)
		if err != nil {
			log.Err(err).Msg(consts.SpxResourceDeletionFailure)
			httpError.Http(w, r, consts.SpxResourceDeletionFailureCode).Msg(consts.SpxResourceDeletionFailure)
			return
		}
		if resp.StatusCode == http.StatusNotFound && rowsAffected == 0 {
			httpError.Http(w, r, http.StatusNotFound).Str("eid", productEId).Msg(consts.SpxResourceNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	} else {
		ctrlutils.HandleControllerError(w, r, resp, consts.SpxResourceDeletionFailureCode, consts.SpxResourceDeletionFailure)
		return
	}
}

// combineListResult regroup results from db and controller
func combineListResult(concatResults map[string][]interface{}, resources []model.Product, mapResourceCheck map[uuid.UUID]bool) []VPCFullResponse {
	combineResults := make([]VPCFullResponse, 0)
	for azCode, results := range concatResults {
		for _, result := range results {
			mapResult := result.(map[string]interface{})
			found := false
			for _, p := range resources {
				if p.ID.String() == mapResult["id"] {
					combineResults = append(combineResults, VPCFullResponse{
						ProductResponse: ProductResponse{
							ID:            p.ID.String(),
							EId:           mapResult["eid"].(string),
							ProductName:   p.ProductName,
							CodeAZ:        azCode, // we use az code to handle instance under PRA
							ProductTypeId: p.ProductTypeId,
							Gitops:        mapResult["gitops"].(string),
						},
						Vpc: mapResult["vpc"],
					})
					mapResourceCheck[p.ID] = true
					found = true
					break
				}
			}

			// If only gitops
			if !found {
				combineResults = append(combineResults, VPCFullResponse{
					ProductResponse: ProductResponse{
						ID:          mapResult["id"].(string),
						EId:         mapResult["eid"].(string),
						ProductName: mapResult["productName"].(string),
						CodeAZ:      azCode,
						Gitops:      mapResult["gitops"].(string),
					},
					Vpc: mapResult["vpc"],
				})
			}
		}

	}

	// Check for not found resources
	for _, p := range resources {
		if mapResourceCheck[p.ID] == false {
			combineResults = append(combineResults, VPCFullResponse{
				ProductResponse: ProductResponse{
					ID:            p.ID.String(),
					EId:           p.EffectiveID,
					ProductName:   p.ProductName,
					CodeAZ:        p.CodeAZ,
					ProductTypeId: p.ProductTypeId,
					Gitops:        "false",
				},
			})
		}
	}

	slices.SortFunc(combineResults, func(a, b VPCFullResponse) int {
		return controller.CompareProductResult(a.ProductResponse, b.ProductResponse)
	})

	return combineResults
}

// ProductResponse is the shared response base defined by the controller kit.
type ProductResponse = controller.ProductResponse

type CreateVPCBody struct {
	General struct {
		ProductName string `json:"productName" validate:"max=63"`
	} `json:"general"`
}

type UpdateVPCBody struct {
	General struct {
		ProductName string `json:"productName" validate:"max=63"`
	} `json:"general"`
	StaticRoutes []StaticRoute `json:"staticRoutes"`
	// Peerings replaces the peerings of the VPC: kept when absent, all removed when empty.
	// Requires the permission to read the VPCs of the project. No static route is added: route the traffic
	// towards the next hops of the links (vpc.spec.peerings[].link) with StaticRoutes
	Peerings *[]PeeringInput `json:"peerings,omitempty"`
}

// CreateVPCSpxControllerBody stays in the controller kit because defaultInit reuses
// it; alias it here for local use.
type CreateVPCSpxControllerBody = controller.CreateVPCSpxControllerBody

// UpdateVPCSpxControllerBody is the body send to superphenix-controller to update a VPC,
// absent fields are kept by the controller
type UpdateVPCSpxControllerBody struct {
	StaticRoutes *[]StaticRoute  `json:"staticRoutes,omitempty"`
	Peerings     *[]PeeringInput `json:"peerings,omitempty"`
}

type StaticRoute struct {
	Policy     string `json:"policy"`
	CIDR       string `json:"cidr"`
	NextHopIP  string `json:"nextHopIP"`
	RouteTable string `json:"routeTable"`
}

// PeeringInput is a peering of the VPC with another VPC
type PeeringInput struct {
	// Type is internal (a VPC of the same project in the same AZ, see the peering candidates) or external
	// (any VPC, given by its effective ID, which is never looked up)
	Type string `json:"type" enums:"internal,external"`
	// VPC is the peer: its local or effective ID when internal, its effective ID (spx-<uuid>) when external
	VPC string `json:"vpc"`
	// Range overrides the /30 of the link (169.254.x.y/30), picked from a hash of the two VPCs by default.
	// The peer must set the same range. Mutually exclusive with LocalConnectIP/RemoteConnectIP
	Range string `json:"range,omitempty"`
	// LocalConnectIP overrides the address of this VPC (169.254.x.y/30), requires RemoteConnectIP. The peer must
	// set the mirrored addresses
	LocalConnectIP string `json:"localConnectIP,omitempty"`
	// RemoteConnectIP overrides the address of the peer (169.254.x.y), the other one of the /30 and the next hop
	RemoteConnectIP string `json:"remoteConnectIP,omitempty"`
	// Reciprocal also declares the peering on the peer VPC, internal peerings only
	Reciprocal bool `json:"reciprocal,omitempty"`
}

// PeeringCandidate is a VPC of the same project and AZ that can be used in an internal peering
type PeeringCandidate struct {
	EId         string `json:"eid"`
	ID          string `json:"id"`
	ProductName string `json:"productName"`
	Gitops      string `json:"gitops"`
	// Peered reports whether the VPC already declares a peering to the candidate
	Peered bool `json:"peered"`
	// DeclaresPeering reports whether the candidate already declares a peering to the VPC
	DeclaresPeering bool `json:"declaresPeering"`
	// ReciprocalAllowed reports whether the peering can also be declared on the candidate (reciprocal)
	ReciprocalAllowed bool `json:"reciprocalAllowed"`
}

type VPCFullResponse struct {
	ProductResponse `json:",inline"`
	Vpc             interface{} `json:"vpc"`
}
