package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"reflect"
	"time"

	"github.com/RedHatInsights/chrome-service-backend/config"
	"github.com/RedHatInsights/chrome-service-backend/rest/database"
	"github.com/RedHatInsights/chrome-service-backend/rest/models"
	"github.com/RedHatInsights/chrome-service-backend/rest/util"

	"gorm.io/datatypes"
)

type IntercomApp string
type IntercomPayload struct {
	Prod string `json:"prod,omitempty"`
	Dev  string `json:"dev,omitempty"`
}

const (
	OpenShift           IntercomApp = "openshift"
	Acs                 IntercomApp = "acs"
	Ansible             IntercomApp = "ansible"
	AnsibleDashboard    IntercomApp = "ansibleDashboard"
	AutomationHub       IntercomApp = "automationHub"
	AutomationAnalytics IntercomApp = "automationAnalytics"
	DBAAS               IntercomApp = "dbaas"
	ActivationKeys      IntercomApp = "activationKeys"
	Advisor             IntercomApp = "advisor"
	Compliance          IntercomApp = "compliance"
	Connector           IntercomApp = "connector"
	ContentSources      IntercomApp = "contentSources"
	Dashboard           IntercomApp = "dashboard"
	ImageBuilder        IntercomApp = "imageBuilder"
	Inventory           IntercomApp = "inventory"
	Malware             IntercomApp = "malware"
	Patch               IntercomApp = "patch"
	Policies            IntercomApp = "policies"
	Registration        IntercomApp = "registration"
	Remediations        IntercomApp = "remediations"
	Vulnerability       IntercomApp = "vulnerability"
)

func (ib IntercomApp) IsValidApp() error {
	switch ib {
	case OpenShift, Ansible, Acs, AnsibleDashboard, AutomationHub, AutomationAnalytics, DBAAS, ActivationKeys, Advisor, Compliance, Connector, ContentSources, Dashboard, ImageBuilder, Inventory, Malware, Patch, Policies, Registration, Remediations, Vulnerability:
		return nil
	}

	return fmt.Errorf("invalid intercom bundle string. Expected one like %s, got %s", OpenShift, ib)
}

func parseUserBundles(user models.UserIdentity) (map[string]bool, error) {
	bundles := make(map[string]bool)
	// make sure not to potentially marshal nil to map
	if user.VisitedBundles == nil {
		return bundles, nil
	}
	err := json.Unmarshal(user.VisitedBundles, &bundles)
	return bundles, err
}

// GetUserIdentityData enriches the request identity with fields that must be read from storage.
func GetUserIdentityData(ctx context.Context, user models.UserIdentity) (models.UserIdentity, error) {
	persisted, err := loadVisitedBundles(ctx, user.ID)
	if err != nil {
		return user, err
	}
	user.VisitedBundles = persisted.VisitedBundles
	var favoritePages []models.FavoritePage
	err = database.DB.WithContext(ctx).Model(&user).Association("FavoritePages").Find(&favoritePages)
	user.FavoritePages = favoritePages
	return user, err
}

// ReadVisitedBundles returns the current visits independently of the local identity cache.
func ReadVisitedBundles(ctx context.Context, id uint) (map[string]bool, error) {
	persisted, err := loadVisitedBundles(ctx, id)
	if err != nil {
		return nil, err
	}
	return GetVisitedBundles(persisted)
}

func loadVisitedBundles(ctx context.Context, id uint) (models.UserIdentity, error) {
	// Another replica can commit a visit without invalidating this process's cache.
	var persisted models.UserIdentity
	err := database.DB.WithContext(ctx).Select("visited_bundles").Where("id = ?", id).Take(&persisted).Error
	return persisted, err
}

// Set visited bundle
func AddVisitedBundle(user models.UserIdentity, bundle string) (models.UserIdentity, error) {
	bundles, err := parseUserBundles(user)
	if err != nil {
		return models.UserIdentity{}, err
	}
	// if the bundles object does not exist create it
	if bundles == nil {
		bundles = make(map[string]bool)
		err := json.Unmarshal([]byte(`{}`), &bundles)
		if err != nil {
			return user, err
		}
	}
	bundles[bundle] = true
	b, err := json.Marshal(bundles)
	if err != nil {
		return models.UserIdentity{}, err
	}
	// update the bundle reference for the function scope
	user.VisitedBundles = b
	err = database.DB.Model(&user).Update("visited_bundles", bundles).Error
	return user, err
}

func GetVisitedBundles(user models.UserIdentity) (map[string]bool, error) {
	return parseUserBundles(user)
}

// Create the user object and add the row if not already in DB
func CreateIdentity(userId string, skipCache bool) (models.UserIdentity, error) {
	identity := models.UserIdentity{
		AccountId:        userId,
		FirstLogin:       true,
		DayOne:           true,
		LastLogin:        time.Now(),
		LastVisitedPages: datatypes.NewJSONType([]models.VisitedPage{}),
		FavoritePages:    []models.FavoritePage{},
		SelfReport:       models.SelfReport{},
		VisitedBundles:   nil,
		ActiveWorkspace:  "default",
	}
	err := json.Unmarshal([]byte(`{}`), &identity.VisitedBundles)
	if err != nil {
		return models.UserIdentity{}, err
	}

	/**
	* Because we pass the object from the middleware to the rest of the application,
	* we don't have to worry about invalidation the cache, as the object is passed by reference
	* saves a lot DB queries.
	 */
	cachedIdentity, ok := util.UsersCache.Get(userId)
	if !skipCache && ok {
		return cachedIdentity, nil
	}

	res := database.DB.Where("account_id = ?", userId).FirstOrCreate(&identity)
	err = res.Error

	// set the cache after successful DB operation
	if err == nil {
		util.UsersCache.Set(userId, identity)
	}

	return identity, err
}

func encodeKey(namespace string, userId string) (string, error) {
	var intercomHash hash.Hash
	var err error
	c := config.Get()
	v := reflect.ValueOf(c.IntercomConfig)
	key := reflect.Indirect(v).FieldByName(string(namespace))
	if key.IsValid() {
		intercomHash = hmac.New(sha256.New, []byte(key.String()))
		_, err = intercomHash.Write([]byte(userId))
		if err != nil {
			return "", err
		}
		return hex.EncodeToString(intercomHash.Sum(nil)), nil
	}

	// is not a valid key, do not encode
	return "", nil
}

func GetUserIntercomHash(userId string, namespace IntercomApp) (IntercomPayload, error) {
	err := namespace.IsValidApp()
	response := IntercomPayload{}
	if err != nil {
		return response, nil
	}
	devNamespace := fmt.Sprintf("%s_dev", namespace)

	prodKey, err := encodeKey(string(namespace), userId)
	if err != nil {
		return response, err
	}
	response.Prod = prodKey

	devKey, err := encodeKey(devNamespace, userId)

	if err != nil {
		return response, err
	}
	response.Dev = devKey
	return response, nil
}

func UpdateUserPreview(identity *models.UserIdentity, preview bool) error {
	identity.UIPreview = preview
	return database.DB.Model(identity).Update("ui_preview", preview).Error
}

func MarkPreviewSeen(identity *models.UserIdentity) error {
	return database.DB.Model(identity).Updates(models.UserIdentity{UIPreviewSeen: true}).Error
}

func UpdateActiveWorkspace(identity *models.UserIdentity, workspace string) error {
	identity.ActiveWorkspace = workspace
	err := database.DB.Model(identity).Update("active_workspace", workspace).Error

	// set the cache after successful DB operation
	if err == nil {
		util.UsersCache.Set(identity.AccountId, *identity)
	}

	return err
}
